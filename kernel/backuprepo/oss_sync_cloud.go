// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package backuprepo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/88250/gulu"
	"github.com/siyuan-note/dejavu/cloud"
	"github.com/siyuan-note/dejavu/entity"
	dejavuutil "github.com/siyuan-note/dejavu/util"
)

const (
	ossSyncLockReleased = "YOUTHLITE_OSS_SYNC_LOCK_RELEASED_V1"
	ossSyncHeadPrefix   = "heads/"
	ossSyncLockRelPath  = "meta/lock-sync.enc"
)

// OSSSyncCloudOptions 定义面向 Dejavu 双向同步的阿里云 OSS 适配层配置。
type OSSSyncCloudOptions struct {
	Store          ObjectStore
	RepoID         string
	RepoPath       string
	DeviceID       string
	MasterKey      []byte
	ConcurrentReqs int
	InitialHeadSeq int
	InitialIndexID string
}

type ossSyncHeadRecord struct {
	Seq       int    `json:"seq"`
	IndexID   string `json:"indexID"`
	DeviceID  string `json:"deviceID,omitempty"`
	UpdatedAt int64  `json:"updatedAt"`
}

// OSSSyncCloud 实现 dejavu/cloud.Cloud 与 conditionalCloudRef 接口：
//   - 所有同步对象隔离在 youthlite-backup/<repoID>/sync/ 下，不改动备份快照与现有 RAM 最小权限策略；
//   - 无需 oss:DeleteObject 权限：refs/latest 映射为单调递增不可变序列 heads/<seq>.enc，经 x-oss-forbid-overwrite（HTTP 409）实现无锁原子 CAS；
//   - lock-sync 释放时覆写加密墓碑而非删除对象；
//   - 非 objects/ 路径的索引、引用、锁与清单全部使用仓库 32 字节 MasterKey 执行 AES-256-GCM+AAD 客户端加密，云端零明文泄露。
type OSSSyncCloud struct {
	*cloud.BaseCloud
	store      ObjectStore
	repoID     string
	syncRoot   string
	deviceID   string
	masterKey  []byte
	concurrent int
	uploads    uploadWindow

	headMu          sync.Mutex
	lastKnownSeq    int
	lastKnownIndex  string
	lastKnownActive bool
}

// NewOSSSyncCloud 创建绑定到指定加密仓库的 OSS 双向同步云端适配层。
func NewOSSSyncCloud(opts OSSSyncCloudOptions) (*OSSSyncCloud, error) {
	if opts.Store == nil {
		return nil, errors.New("oss sync cloud requires an object store")
	}
	if !IsValidSafeID(opts.RepoID) {
		return nil, fmt.Errorf("%w: invalid repo ID %q", ErrInvalidID, opts.RepoID)
	}
	if len(opts.MasterKey) != MasterKeySize {
		return nil, fmt.Errorf("%w: master key must be %d bytes", ErrCorruptObject, MasterKeySize)
	}
	if strings.TrimSpace(opts.RepoPath) == "" {
		return nil, errors.New("oss sync cloud requires local repo path")
	}
	conc := opts.ConcurrentReqs
	if conc < 1 {
		conc = 3
	}
	if conc > 16 {
		conc = 16
	}
	mk := make([]byte, MasterKeySize)
	copy(mk, opts.MasterKey)
	base := &cloud.BaseCloud{
		Conf: &cloud.Conf{
			Dir:           "sync",
			RepoPath:      opts.RepoPath,
			AvailableSize: 1 << 50,
		},
	}
	c := &OSSSyncCloud{
		BaseCloud:       base,
		store:           opts.Store,
		repoID:          opts.RepoID,
		syncRoot:        path.Join(CloudRootPrefix, opts.RepoID, "sync"),
		deviceID:        strings.TrimSpace(opts.DeviceID),
		masterKey:       mk,
		concurrent:      conc,
		uploads:         uploadWindow{limit: conc},
		lastKnownSeq:    opts.InitialHeadSeq,
		lastKnownIndex:  strings.TrimSpace(opts.InitialIndexID),
		lastKnownActive: opts.InitialHeadSeq > 0 && IsValidHex40(strings.TrimSpace(opts.InitialIndexID)),
	}
	base.Cloud = c
	return c, nil
}

// CurrentHead 返回当前适配层已知的最新单调序列号与对应索引 ID。
func (c *OSSSyncCloud) CurrentHead() (seq int, indexID string) {
	c.headMu.Lock()
	defer c.headMu.Unlock()
	return c.lastKnownSeq, c.lastKnownIndex
}

// HasRemoteUpdate 以最小请求数检测云端是否存在高于 localSeq 的新提交（无变更时仅 1 次 HEAD 请求）。
func (c *OSSSyncCloud) HasRemoteUpdate(ctx context.Context, localSeq int) (remoteSeq int, changed bool, err error) {
	if localSeq > 0 {
		exists, e := c.store.Exists(ctx, c.headCloudKey(localSeq+1))
		if e != nil {
			return 0, false, e
		}
		if !exists {
			return localSeq, false, nil
		}
	}
	rec, ok, err := c.readLatestHead(ctx, true)
	if err != nil {
		return 0, false, err
	}
	if !ok {
		return 0, false, nil
	}
	return rec.Seq, rec.Seq != localSeq, nil
}

func (c *OSSSyncCloud) ctx() context.Context {
	if c.BaseCloud != nil && c.BaseCloud.Context() != nil {
		return c.BaseCloud.Context()
	}
	return context.Background()
}

func (c *OSSSyncCloud) headCloudKey(seq int) string {
	return path.Join(c.syncRoot, ossSyncHeadPrefix, fmt.Sprintf("%010d.enc", seq))
}

func parseHeadSeqFromKey(syncRoot, key string) (int, bool) {
	prefix := path.Join(syncRoot, ossSyncHeadPrefix) + "/"
	if !strings.HasPrefix(key, prefix) || !strings.HasSuffix(key, ".enc") {
		return 0, false
	}
	raw := strings.TrimSuffix(strings.TrimPrefix(key, prefix), ".enc")
	if len(raw) == 0 || strings.Contains(raw, "/") {
		return 0, false
	}
	seq, err := strconv.Atoi(raw)
	if err != nil || seq <= 0 {
		return 0, false
	}
	return seq, true
}

func formatHeadETag(seq int) string {
	return fmt.Sprintf("seq:%010d", seq)
}

func parseHeadETag(etag string) (int, error) {
	if !strings.HasPrefix(etag, "seq:") {
		return 0, fmt.Errorf("invalid sync head etag %q", etag)
	}
	seq, err := strconv.Atoi(strings.TrimPrefix(etag, "seq:"))
	if err != nil || seq < 0 {
		return 0, fmt.Errorf("invalid sync head etag %q", etag)
	}
	return seq, nil
}

func normalizeRelPath(filePath string) (string, error) {
	clean := path.Clean("/" + strings.ReplaceAll(strings.TrimSpace(filePath), "\\", "/"))
	clean = strings.TrimPrefix(clean, "/")
	if clean == "" || clean == "." || strings.HasPrefix(clean, "..") {
		return "", fmt.Errorf("%w: invalid sync object path %q", ErrInvalidID, filePath)
	}
	return clean, nil
}

func isPreEncryptedDejavuObject(rel string) bool {
	return strings.HasPrefix(rel, "objects/")
}

func (c *OSSSyncCloud) cloudKeyForRel(rel string) string {
	if rel == "lock-sync" {
		return path.Join(c.syncRoot, ossSyncLockRelPath)
	}
	return path.Join(c.syncRoot, rel)
}

func (c *OSSSyncCloud) readLatestHead(ctx context.Context, forceScan bool) (ossSyncHeadRecord, bool, error) {
	c.headMu.Lock()
	knownSeq := c.lastKnownSeq
	knownIdx := c.lastKnownIndex
	knownActive := c.lastKnownActive
	c.headMu.Unlock()

	// 快速路径：已知上次序列号时仅探测 seq+1 是否存在，无更新仅耗时 1 次 HEAD 请求。
	if !forceScan && knownActive && knownSeq > 0 {
		nextExists, err := c.store.Exists(ctx, c.headCloudKey(knownSeq+1))
		if err != nil {
			return ossSyncHeadRecord{}, false, err
		}
		if !nextExists {
			return ossSyncHeadRecord{Seq: knownSeq, IndexID: knownIdx}, true, nil
		}
	}

	items, err := c.store.List(ctx, path.Join(c.syncRoot, ossSyncHeadPrefix)+"/")
	if err != nil {
		return ossSyncHeadRecord{}, false, err
	}
	maxSeq := 0
	for _, item := range items {
		if seq, ok := parseHeadSeqFromKey(c.syncRoot, item.Key); ok && seq > maxSeq {
			maxSeq = seq
		}
	}
	if maxSeq == 0 {
		return ossSyncHeadRecord{}, false, nil
	}
	raw, err := c.store.Get(ctx, c.headCloudKey(maxSeq))
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return ossSyncHeadRecord{}, false, nil
		}
		return ossSyncHeadRecord{}, false, err
	}
	plain, err := DecryptEnvelope(c.masterKey, c.repoID, "sync-head", fmt.Sprintf("%010d", maxSeq), raw)
	if err != nil {
		return ossSyncHeadRecord{}, false, err
	}
	var rec ossSyncHeadRecord
	if err := json.Unmarshal(plain, &rec); err != nil {
		return ossSyncHeadRecord{}, false, fmt.Errorf("%w: unmarshal sync head %d: %v", ErrCorruptObject, maxSeq, err)
	}
	if rec.Seq != maxSeq || !IsValidHex40(rec.IndexID) {
		return ossSyncHeadRecord{}, false, fmt.Errorf("%w: invalid sync head payload seq=%d index=%q", ErrCorruptObject, rec.Seq, rec.IndexID)
	}
	c.headMu.Lock()
	if maxSeq >= c.lastKnownSeq {
		c.lastKnownSeq = maxSeq
		c.lastKnownIndex = rec.IndexID
		c.lastKnownActive = true
	}
	c.headMu.Unlock()
	return rec, true, nil
}

// DownloadObjectIfChanged 实现 dejavu conditionalCloudRef / conditionalCloudReader 接口。
// 第 3 个返回值遵循 dejavu 约定：unchanged == true 表示与传入 etag 一致（未变化）。
func (c *OSSSyncCloud) DownloadObjectIfChanged(key, etag string) ([]byte, string, bool, error) {
	rel, err := normalizeRelPath(key)
	if err != nil {
		return nil, "", false, err
	}
	if rel == "refs/latest" {
		rec, exists, err := c.readLatestHead(c.ctx(), false)
		if err != nil {
			return nil, "", false, err
		}
		if !exists {
			return nil, "", false, cloud.ErrCloudObjectNotFound
		}
		curETag := formatHeadETag(rec.Seq)
		if etag != "" && etag == curETag {
			return nil, curETag, true, nil
		}
		return []byte(rec.IndexID), curETag, false, nil
	}
	data, err := c.DownloadObject(rel)
	if err != nil {
		return nil, "", false, err
	}
	return data, "", false, nil
}

// UploadBytesIfUnchanged 实现 dejavu conditionalCloudRef 接口，经 x-oss-forbid-overwrite 原子提交下一序号头指针。
func (c *OSSSyncCloud) UploadBytesIfUnchanged(key string, data []byte, etag string, exists bool) (int64, error) {
	rel, err := normalizeRelPath(key)
	if err != nil {
		return 0, err
	}
	if rel != "refs/latest" {
		return c.UploadBytes(rel, data, true)
	}
	expectedSeq := 0
	if exists {
		expectedSeq, err = parseHeadETag(etag)
		if err != nil {
			return 0, cloud.ErrCloudObjectChanged
		}
	}
	indexID := strings.TrimSpace(string(data))
	if !IsValidHex40(indexID) {
		return 0, fmt.Errorf("%w: invalid sync index ID %q", ErrInvalidID, indexID)
	}
	nextSeq := expectedSeq + 1
	rec := ossSyncHeadRecord{
		Seq:       nextSeq,
		IndexID:   indexID,
		DeviceID:  c.deviceID,
		UpdatedAt: time.Now().UnixMilli(),
	}
	plain, err := json.Marshal(rec)
	if err != nil {
		return 0, err
	}
	sealed, err := EncryptEnvelope(c.masterKey, c.repoID, "sync-head", fmt.Sprintf("%010d", nextSeq), plain)
	if err != nil {
		return 0, err
	}
	if err := c.store.Put(c.ctx(), c.headCloudKey(nextSeq), sealed, PutOptions{
		ForbidOverwrite: true,
	}); err != nil {
		if errors.Is(err, ErrAlreadyExists) {
			return 0, cloud.ErrCloudObjectChanged
		}
		return 0, err
	}
	c.headMu.Lock()
	if nextSeq >= c.lastKnownSeq {
		c.lastKnownSeq = nextSeq
		c.lastKnownIndex = indexID
		c.lastKnownActive = true
	}
	c.headMu.Unlock()
	return int64(len(sealed)), nil
}

func (c *OSSSyncCloud) CreateRepo(name string) error {
	return nil
}

func (c *OSSSyncCloud) RemoveRepo(name string) error {
	return cloud.ErrUnsupported
}

func (c *OSSSyncCloud) GetRepos() ([]*cloud.Repo, int64, error) {
	return []*cloud.Repo{{Name: c.repoID}}, 0, nil
}

func (c *OSSSyncCloud) UploadObject(filePath string, overwrite bool) (int64, error) {
	abs := filepath.Join(c.Conf.RepoPath, filepath.FromSlash(filePath))
	data, err := os.ReadFile(abs)
	if err != nil {
		return 0, err
	}
	return c.UploadBytes(filePath, data, overwrite)
}

func (c *OSSSyncCloud) UploadBytes(filePath string, data []byte, overwrite bool) (int64, error) {
	rel, err := normalizeRelPath(filePath)
	if err != nil {
		return 0, err
	}
	if rel == "refs/latest" {
		rec, exists, err := c.readLatestHead(c.ctx(), true)
		if err != nil {
			return 0, err
		}
		etag := ""
		if exists {
			etag = formatHeadETag(rec.Seq)
		}
		return c.UploadBytesIfUnchanged(rel, data, etag, exists)
	}

	payload := data
	if !isPreEncryptedDejavuObject(rel) {
		kind := "sync-meta"
		if rel == "lock-sync" {
			kind = "sync-lock"
		}
		payload, err = EncryptEnvelope(c.masterKey, c.repoID, kind, rel, data)
		if err != nil {
			return 0, err
		}
	}

	cloudKey := c.cloudKeyForRel(rel)
	if !overwrite && isPreEncryptedDejavuObject(rel) {
		err = c.putChunk(c.ctx(), cloudKey, payload)
	} else {
		err = c.store.Put(c.ctx(), cloudKey, payload, PutOptions{ForbidOverwrite: !overwrite})
	}
	if err != nil {
		if !overwrite && errors.Is(err, ErrAlreadyExists) {
			return 0, nil
		}
		return 0, err
	}
	return int64(len(payload)), nil
}

func (c *OSSSyncCloud) DownloadObject(filePath string) ([]byte, error) {
	rel, err := normalizeRelPath(filePath)
	if err != nil {
		return nil, err
	}
	if rel == "refs/latest" {
		rec, exists, err := c.readLatestHead(c.ctx(), false)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, cloud.ErrCloudObjectNotFound
		}
		return []byte(rec.IndexID), nil
	}
	raw, err := c.store.Get(c.ctx(), c.cloudKeyForRel(rel))
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, cloud.ErrCloudObjectNotFound
		}
		return nil, err
	}
	if isPreEncryptedDejavuObject(rel) {
		return raw, nil
	}
	kind := "sync-meta"
	if rel == "lock-sync" {
		kind = "sync-lock"
	}
	plain, err := DecryptEnvelope(c.masterKey, c.repoID, kind, rel, raw)
	if err != nil {
		return nil, cloud.ErrDecryptFailed
	}
	if rel == "lock-sync" && string(plain) == ossSyncLockReleased {
		return nil, cloud.ErrCloudObjectNotFound
	}
	return plain, nil
}

func (c *OSSSyncCloud) RemoveObject(filePath string) error {
	rel, err := normalizeRelPath(filePath)
	if err != nil {
		return err
	}
	// lock-sync 采用加密墓碑覆写释放，无需 RAM 授予 oss:DeleteObject 权限。
	if rel == "lock-sync" {
		sealed, err := EncryptEnvelope(c.masterKey, c.repoID, "sync-lock", rel, []byte(ossSyncLockReleased))
		if err != nil {
			return err
		}
		return c.store.Put(c.ctx(), c.cloudKeyForRel(rel), sealed, PutOptions{
			ForbidOverwrite: false,
		})
	}
	if err := c.store.Delete(c.ctx(), c.cloudKeyForRel(rel)); err != nil {
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrAccessDenied) {
			return nil
		}
		return err
	}
	return nil
}

func (c *OSSSyncCloud) ListObjects(pathPrefix string) (map[string]*entity.ObjectInfo, error) {
	rel := strings.Trim(strings.ReplaceAll(strings.TrimSpace(pathPrefix), "\\", "/"), "/")
	fullPrefix := c.syncRoot + "/"
	if rel != "" {
		fullPrefix = path.Join(c.syncRoot, rel) + "/"
	}
	items, err := c.store.List(c.ctx(), fullPrefix)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*entity.ObjectInfo, len(items))
	for _, item := range items {
		sub := strings.TrimPrefix(item.Key, fullPrefix)
		if sub == "" || sub == item.Key {
			continue
		}
		out[sub] = &entity.ObjectInfo{Path: sub, Size: item.Size}
	}
	return out, nil
}

func (c *OSSSyncCloud) GetTags() ([]*cloud.Ref, error) {
	return []*cloud.Ref{}, nil
}

func (c *OSSSyncCloud) GetIndexes(page int) ([]*entity.Index, int, int, error) {
	data, err := c.DownloadObject("indexes-v2.json")
	if err != nil {
		if errors.Is(err, cloud.ErrCloudObjectNotFound) {
			return []*entity.Index{}, 0, 0, nil
		}
		return nil, 0, 0, err
	}
	data, err = dejavuutil.DecodeCloudMetadata(data)
	if err != nil {
		return nil, 0, 0, err
	}
	indexesJSON := &cloud.Indexes{}
	if err = gulu.JSON.UnmarshalJSON(data, indexesJSON); err != nil {
		return nil, 0, 0, err
	}
	totalCount := len(indexesJSON.Indexes)
	pageSize := 32
	pageCount := (totalCount + pageSize - 1) / pageSize
	if page < 1 {
		page = 1
	}
	start := (page - 1) * pageSize
	if start >= totalCount {
		return []*entity.Index{}, pageCount, totalCount, nil
	}
	end := start + pageSize
	if end > totalCount {
		end = totalCount
	}
	out := make([]*entity.Index, 0, end-start)
	for _, entry := range indexesJSON.Indexes[start:end] {
		idx, getErr := c.GetIndex(entry.ID)
		if getErr != nil {
			continue
		}
		idx.Files = nil
		out = append(out, idx)
	}
	return out, pageCount, totalCount, nil
}

func (c *OSSSyncCloud) GetRefsFiles() ([]string, []*cloud.Ref, error) {
	rec, exists, err := c.readLatestHead(c.ctx(), true)
	if err != nil || !exists {
		return []string{}, []*cloud.Ref{}, err
	}
	idx, err := c.GetIndex(rec.IndexID)
	if err != nil {
		return nil, nil, err
	}
	refs := []*cloud.Ref{{Name: "latest", ID: rec.IndexID}}
	return gulu.Str.RemoveDuplicatedElem(idx.Files), refs, nil
}

func (c *OSSSyncCloud) GetChunks(checkChunkIDs []string) ([]string, error) {
	if len(checkChunkIDs) == 0 {
		return []string{}, nil
	}
	unique := gulu.Str.RemoveDuplicatedElem(checkChunkIDs)
	workers := c.concurrent
	if workers > len(unique) {
		workers = len(unique)
	}
	ctx, cancel := context.WithCancel(c.ctx())
	defer cancel()

	jobs := make(chan string, len(unique))
	for _, id := range unique {
		jobs <- id
	}
	close(jobs)

	var (
		mu       sync.Mutex
		missing  []string
		firstErr error
		wg       sync.WaitGroup
	)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range jobs {
				if ctx.Err() != nil {
					return
				}
				if len(id) < 3 {
					continue
				}
				key := path.Join(c.syncRoot, "objects", id[:2], id[2:])
				ex, err := c.store.Exists(ctx, key)
				if err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = err
						cancel()
					}
					mu.Unlock()
					return
				}
				if !ex {
					mu.Lock()
					missing = append(missing, id)
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	if missing == nil {
		missing = []string{}
	}
	return missing, nil
}

func (c *OSSSyncCloud) GetIndex(id string) (*entity.Index, error) {
	data, err := c.DownloadObject(path.Join("indexes", id))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, cloud.ErrCloudObjectNotFound
	}
	data, err = dejavuutil.DecodeCloudMetadata(data)
	if err != nil {
		return nil, err
	}
	idx := &entity.Index{}
	if err = gulu.JSON.UnmarshalJSON(data, idx); err != nil {
		return nil, err
	}
	return idx, nil
}

func (c *OSSSyncCloud) GetStat() (*cloud.Stat, error) {
	return &cloud.Stat{}, nil
}

func (c *OSSSyncCloud) GetConf() *cloud.Conf {
	return c.BaseCloud.Conf
}

func (c *OSSSyncCloud) GetAvailableSize() int64 {
	return c.BaseCloud.Conf.AvailableSize
}

func (c *OSSSyncCloud) AddTraffic(*cloud.Traffic) {}

func (c *OSSSyncCloud) GetConcurrentReqs() int {
	return c.concurrent
}
