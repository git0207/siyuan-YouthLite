// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package backuprepo

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/siyuan-note/dejavu"
	"github.com/siyuan-note/eventbus"
)

// SnapshotManifest 保存在云端 snapshots/<deviceID>/<snapshotID>.json（经 AES-256-GCM 加密封装）。
type SnapshotManifest struct {
	Version            int    `json:"version"`
	RepoID             string `json:"repoID"`
	SnapshotID         string `json:"snapshotID"`
	IndexID            string `json:"indexID"`
	DeviceID           string `json:"deviceID"`
	DeviceName         string `json:"deviceName"`
	DeviceOS           string `json:"deviceOS"`
	CreatedAt          int64  `json:"createdAt"`
	Memo               string `json:"memo"`
	FileCount          int    `json:"fileCount"`
	TotalSize          int64  `json:"totalSize"`
	UniqueChunkCount   int    `json:"uniqueChunkCount"`
	UploadedFiles      int    `json:"uploadedFiles"`
	UploadedChunks     int    `json:"uploadedChunks"`
	DeduplicatedFiles  int    `json:"deduplicatedFiles"`
	DeduplicatedChunks int    `json:"deduplicatedChunks"`
	UploadedBytes      int64  `json:"uploadedBytes"`
	LastLANSyncAt      int64  `json:"lastLANSyncAt,omitempty"`
	EncryptedIndexHash string `json:"encryptedIndexHash"`
	PlainIndexHash     string `json:"plainIndexHash"`
}

// PendingSnapshot 持久化记录已创建本地快照但尚未完成云端发布的任务，支持中断后续传。
type PendingSnapshot struct {
	RepoID        string `json:"repoID"`
	SnapshotID    string `json:"snapshotID"`
	IndexID       string `json:"indexID"`
	DeviceID      string `json:"deviceID"`
	DeviceName    string `json:"deviceName"`
	DeviceOS      string `json:"deviceOS"`
	CreatedAt     int64  `json:"createdAt"`
	Memo          string `json:"memo"`
	LastLANSyncAt int64  `json:"lastLANSyncAt,omitempty"`
}

// LocalBackupState 保存在 <workspace>/backup-repo/state/state.json 中，区分本地快照与云端已发布状态。
type LocalBackupState struct {
	Version                 int              `json:"version"`
	RepoID                  string           `json:"repoID"`
	LastLocalIndexID        string           `json:"lastLocalIndexID,omitempty"`
	LastPublishedIndexID    string           `json:"lastPublishedIndexID,omitempty"`
	LastPublishedSnapshotID string           `json:"lastPublishedSnapshotID,omitempty"`
	LastPublishedAt         int64            `json:"lastPublishedAt,omitempty"`
	LastCheckedAt           int64            `json:"lastCheckedAt,omitempty"`
	Pending                 *PendingSnapshot `json:"pending,omitempty"`
}

// EngineOptions 配置独立备份仓库的运行上下文。
type EngineOptions struct {
	WorkspaceDir string
	RepoID       string
	DeviceID     string
	DeviceName   string
	DeviceOS     string
	MasterKey    []byte
	Store        ObjectStore
}

// BackupProgress 描述备份执行期间的实时阶段与进度，供前端轮询展示。
type BackupProgress struct {
	Phase               string `json:"phase"`               // preparing / verifying / uploading / publishing / completed / skipped / failed
	Done                int    `json:"done"`                // 当前阶段已完成项数
	Total               int    `json:"total"`               // 当前阶段总项数
	UploadedFiles       int    `json:"uploadedFiles"`       // 本次已上传文件记录数
	UploadedChunks      int    `json:"uploadedChunks"`      // 本次已上传数据块数
	DeduplicatedFiles   int    `json:"deduplicatedFiles"`   // 本次去重跳过文件记录数
	DeduplicatedChunks  int    `json:"deduplicatedChunks"`  // 本次去重跳过数据块数
	UploadedBytes       int64  `json:"uploadedBytes"`       // 本次累计上传字节数
	Message             string `json:"message,omitempty"`   // 中文状态摘要
}

// BackupOptions 控制单次备份快照创建与上传行为。
type BackupOptions struct {
	Memo                       string
	FullCheck                  bool
	Force                      bool
	LastLANSyncAt              int64
	VerifyExistingCloudObjects bool
	OnProgress                 func(BackupProgress)
}

// BackupResult 汇总单次备份执行结果。
type BackupResult struct {
	Skipped            bool
	ResumedPending     bool
	SnapshotID         string
	IndexID            string
	FileCount          int
	TotalSize          int64
	UniqueChunkCount   int
	UploadedFiles      int
	UploadedChunks     int
	DeduplicatedFiles  int
	DeduplicatedChunks int
	UploadedBytes      int64
	Manifest           *SnapshotManifest
}

// InitCloudVault 在云端初始化全新的加密备份仓库配置，返回 VaultConfig、32 字节主密钥和离线恢复密钥。
func InitCloudVault(ctx context.Context, store ObjectStore, repoID, passphrase string, kdf KDFParams) (*VaultConfig, []byte, string, error) {
	if store == nil {
		return nil, nil, "", errors.New("object store is nil")
	}
	if repoID == "" {
		var err error
		repoID, err = NewRepoID()
		if err != nil {
			return nil, nil, "", err
		}
	}
	cfg, masterKey, recoveryKey, err := CreateVault(repoID, passphrase, kdf)
	if err != nil {
		return nil, nil, "", err
	}
	if err := SaveVaultConfig(ctx, store, cfg, true); err != nil {
		return nil, nil, "", err
	}
	return cfg, masterKey, recoveryKey, nil
}

// SaveVaultConfig 写入或更新云端 config/vault.json。
func SaveVaultConfig(ctx context.Context, store ObjectStore, cfg *VaultConfig, forbidOverwrite bool) error {
	if store == nil || cfg == nil {
		return errors.New("store and vault config are required")
	}
	key, err := VaultConfigKey(cfg.RepoID)
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return store.Put(ctx, key, raw, PutOptions{ForbidOverwrite: forbidOverwrite})
}

// LoadVaultConfig 从云端读取 config/vault.json。
func LoadVaultConfig(ctx context.Context, store ObjectStore, repoID string) (*VaultConfig, error) {
	if store == nil {
		return nil, errors.New("object store is nil")
	}
	key, err := VaultConfigKey(repoID)
	if err != nil {
		return nil, err
	}
	raw, err := store.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	var cfg VaultConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("%w: parse vault config: %v", ErrCorruptObject, err)
	}
	if cfg.Version != FormatVersion || cfg.RepoID != repoID {
		return nil, fmt.Errorf("%w: vault config version or repoID mismatch", ErrCorruptObject)
	}
	return &cfg, nil
}

// Engine 管理单个工作空间的独立 backup-repo/，与原生 repo/、oss-sync-repo/ 完全隔离。
type Engine struct {
	opts EngineOptions
}

// NewEngine 创建独立备份引擎实例。
func NewEngine(opts EngineOptions) (*Engine, error) {
	if opts.WorkspaceDir == "" {
		return nil, errors.New("workspace directory is required")
	}
	if !IsValidSafeID(opts.RepoID) {
		return nil, fmt.Errorf("%w: repoID %q", ErrInvalidID, opts.RepoID)
	}
	if !IsValidSafeID(opts.DeviceID) {
		return nil, fmt.Errorf("%w: deviceID %q", ErrInvalidID, opts.DeviceID)
	}
	if len(opts.MasterKey) != MasterKeySize {
		return nil, fmt.Errorf("master key must be %d bytes", MasterKeySize)
	}
	if opts.Store == nil {
		return nil, errors.New("object store is required")
	}
	if opts.DeviceName == "" {
		opts.DeviceName = opts.DeviceID
	}
	if opts.DeviceOS == "" {
		opts.DeviceOS = "unknown"
	}
	return &Engine{opts: opts}, nil
}

// LocalVaultDir 为其他仓库隔离索引与状态，原仓库继续使用原目录，切回时可恢复各自的基线。
func LocalVaultDir(root, statePath, repoID string) string {
	var st struct{ RepoID string }
	raw, err := os.ReadFile(filepath.Join(root, statePath))
	if err == nil && json.Unmarshal(raw, &st) == nil && st.RepoID == repoID {
		return root
	}
	if errors.Is(err, os.ErrNotExist) {
		if _, err = os.Stat(filepath.Join(root, "binding")); errors.Is(err, os.ErrNotExist) {
			if _, err = os.Stat(filepath.Join(root, "vaults")); errors.Is(err, os.ErrNotExist) {
				return root
			}
		}
	}
	return filepath.Join(root, "vaults", fmt.Sprintf("%x", sha256.Sum256([]byte(repoID))))
}

// BackupRootDir 返回当前仓库的独立备份根目录。
func (e *Engine) BackupRootDir() string {
	return LocalVaultDir(filepath.Join(e.opts.WorkspaceDir, "backup-repo"), "state/state.json", e.opts.RepoID)
}

// LocalRepoDir 返回独立 Dejavu 仓库路径 <workspace>/backup-repo/repo。
func (e *Engine) LocalRepoDir() string {
	return filepath.Join(e.BackupRootDir(), "repo")
}

// StateFilePath 返回本地备份状态文件路径 <workspace>/backup-repo/state/state.json。
func (e *Engine) StateFilePath() string {
	return filepath.Join(e.BackupRootDir(), "state", "state.json")
}

func (e *Engine) dataDir() string {
	return filepath.Join(e.opts.WorkspaceDir, "data")
}

func (e *Engine) openLocalDejavu() (*dejavu.Repo, error) {
	dataDir := e.dataDir()
	repoDir := e.LocalRepoDir()
	historyDir := filepath.Join(e.BackupRootDir(), "history")
	tempDir := filepath.Join(e.BackupRootDir(), "temp")
	for _, dir := range []string{repoDir, historyDir, tempDir} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return nil, err
		}
	}
	return dejavu.NewRepoWithOptions(dejavu.Options{
		DataPath:             dataDir,
		RepoPath:             repoDir,
		HistoryPath:          historyDir,
		TempPath:             tempDir,
		DeviceID:             e.opts.DeviceID,
		DeviceName:           e.opts.DeviceName,
		DeviceOS:             e.opts.DeviceOS,
		AESKey:               e.opts.MasterKey,
		IgnoreLines:          BackupIgnoreLines(),
		IgnoreRulePath:       "",
		HiddenDirectoryNames: []string{".siyuan"},
		PathFilter: func(info os.FileInfo, abs string) (bool, error) {
			return BackupPathFilter(dataDir, info, abs)
		},
	})
}

// LoadState 读取工作空间内本地备份状态。
func (e *Engine) LoadState() (*LocalBackupState, error) {
	raw, err := os.ReadFile(e.StateFilePath())
	if errors.Is(err, os.ErrNotExist) {
		return &LocalBackupState{Version: FormatVersion, RepoID: e.opts.RepoID}, nil
	}
	if err != nil {
		return nil, err
	}
	var st LocalBackupState
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, fmt.Errorf("%w: parse local backup state: %v", ErrCorruptObject, err)
	}
	if st.RepoID != "" && st.RepoID != e.opts.RepoID {
		return nil, fmt.Errorf("local backup state belongs to repo %q, got %q", st.RepoID, e.opts.RepoID)
	}
	st.Version = FormatVersion
	st.RepoID = e.opts.RepoID
	return &st, nil
}

func (e *Engine) saveState(st *LocalBackupState) error {
	st.Version = FormatVersion
	st.RepoID = e.opts.RepoID
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(e.StateFilePath(), raw, 0600)
}

// PrepareSnapshot 第一阶段：在持有工作空间同步互斥锁期间快速生成本地一致性 Dejavu 快照并持久化待传任务。
// 若无数据变更且没有待续传快照，返回 pending=nil, skipped=true。
func (e *Engine) PrepareSnapshot(ctx context.Context, opts BackupOptions) (pending *PendingSnapshot, skipped bool, resumed bool, err error) {
	if err = ctx.Err(); err != nil {
		return nil, false, false, err
	}
	st, err := e.LoadState()
	if err != nil {
		return nil, false, false, err
	}
	repo, err := e.openLocalDejavu()
	if err != nil {
		return nil, false, false, err
	}
	memo := opts.Memo
	if memo == "" {
		memo = "[Backup] Incremental snapshot"
	}
	silentCtx := map[string]interface{}{eventbus.CtxPushMsg: eventbus.CtxPushMsgToNone}
	index, createdNew, err := repo.IndexWithResultOptions(memo, true, silentCtx, dejavu.IndexOptions{FullCheck: opts.FullCheck})
	if err != nil {
		if errors.Is(err, dejavu.ErrEmptyIndex) {
			return nil, false, false, ErrEmptyWorkspace
		}
		return nil, false, false, err
	}
	st.LastLocalIndexID = index.ID

	// 若之前存在未发布完的待传快照，且本地数据没有产生更新的快照，直接续传原有 pending 快照。
	if !createdNew && st.Pending != nil && st.Pending.IndexID == index.ID {
		p := *st.Pending
		return &p, false, true, nil
	}
	// 本地未发生变化、无待传任务且最新索引已发布，跳过重复备份。
	if !createdNew && st.Pending == nil && st.LastPublishedIndexID == index.ID && !opts.Force {
		st.LastCheckedAt = time.Now().UnixMilli()
		if err = e.saveState(st); err != nil {
			return nil, false, false, err
		}
		return nil, true, false, nil
	}

	now := time.Now()
	snapID, err := NewSnapshotID(now)
	if err != nil {
		return nil, false, false, err
	}
	p := &PendingSnapshot{
		RepoID:        e.opts.RepoID,
		SnapshotID:    snapID,
		IndexID:       index.ID,
		DeviceID:      e.opts.DeviceID,
		DeviceName:    e.opts.DeviceName,
		DeviceOS:      e.opts.DeviceOS,
		CreatedAt:     index.Created,
		Memo:          memo,
		LastLANSyncAt: opts.LastLANSyncAt,
	}
	st.Pending = p
	if err = e.saveState(st); err != nil {
		return nil, false, false, err
	}
	copyP := *p
	return &copyP, false, false, nil
}

// UploadSnapshot 第二阶段：在不持有同步锁的情况下，对固定好的本地快照执行完整性核验、去重增量上传与原子发布。
func (e *Engine) UploadSnapshot(ctx context.Context, pending *PendingSnapshot, opts BackupOptions) (*BackupResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if pending == nil || !IsValidHex40(pending.IndexID) || !IsValidSafeID(pending.SnapshotID) {
		return nil, errors.New("invalid pending snapshot")
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Hour)
	defer cancel()
	release, err := beginVaultUse(ctx, e.opts.Store, e.opts.RepoID, false)
	if err != nil {
		return nil, err
	}
	defer release()

	repo, err := e.openLocalDejavu()
	if err != nil {
		return nil, err
	}
	index, err := repo.GetIndex(pending.IndexID)
	if err != nil {
		return nil, fmt.Errorf("%w: load local index %s: %v", ErrMissingObject, pending.IndexID, err)
	}
	if index.ID != pending.IndexID || !index.VerifyAESKey(e.opts.MasterKey) {
		return nil, fmt.Errorf("%w: local index %s failed key/id verification", ErrCorruptObject, pending.IndexID)
	}
	if len(index.Files) == 0 || index.Count != len(index.Files) {
		return nil, fmt.Errorf("%w: incomplete local index %s", ErrCorruptObject, pending.IndexID)
	}

	emitProgress := func(p BackupProgress) {
		if opts.OnProgress != nil {
			opts.OnProgress(p)
		}
	}
	emitProgress(BackupProgress{Phase: "verifying", Done: 0, Total: len(index.Files), Message: "正在校验本地快照分块完整性……"})

	// 1. 严格本地完整性预检：上传任何数据或发布清单前，核验每个 File 对象和 Chunk 对象的加密与内容哈希。
	seenFile := make(map[string]bool, len(index.Files))
	fileIDs := make([]string, 0, len(index.Files))
	chunkSet := make(map[string]bool)
	chunkIDs := make([]string, 0, len(index.Files))
	chunkSizes := make(map[string]int64)

	for i, fileID := range index.Files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if seenFile[fileID] {
			return nil, fmt.Errorf("%w: duplicate file ID %s in index %s", ErrCorruptObject, fileID, index.ID)
		}
		seenFile[fileID] = true

		rawFile, err := e.readLocalObject(fileID)
		if err != nil {
			return nil, err
		}
		fileObj, err := VerifyFileObject(e.opts.MasterKey, fileID, rawFile)
		if err != nil {
			return nil, err
		}
		fileIDs = append(fileIDs, fileID)

		var sumChunkSize int64
		for _, chunkID := range fileObj.Chunks {
			sz, verified := chunkSizes[chunkID]
			if !verified {
				rawChunk, err := e.readLocalObject(chunkID)
				if err != nil {
					return nil, err
				}
				sz, err = VerifyChunkObject(e.opts.MasterKey, chunkID, rawChunk)
				if err != nil {
					return nil, err
				}
				chunkSizes[chunkID] = sz
				if !chunkSet[chunkID] {
					chunkSet[chunkID] = true
					chunkIDs = append(chunkIDs, chunkID)
				}
			}
			sumChunkSize += sz
		}
		if sumChunkSize != fileObj.Size {
			return nil, fmt.Errorf("%w: file %s (%s) chunk size sum=%d want=%d", ErrCorruptObject, fileID, fileObj.Path, sumChunkSize, fileObj.Size)
		}
		emitProgress(BackupProgress{Phase: "verifying", Done: i + 1, Total: len(index.Files), Message: "正在校验本地快照分块完整性……"})
	}

	sort.Strings(chunkIDs)
	sort.Strings(fileIDs)

	res := &BackupResult{
		SnapshotID:       pending.SnapshotID,
		IndexID:          index.ID,
		FileCount:        len(fileIDs),
		TotalSize:        index.Size,
		UniqueChunkCount: len(chunkIDs),
	}

	totalObjects := len(chunkIDs) + len(fileIDs)
	processedObjects := 0
	emitProgress(BackupProgress{Phase: "uploading", Done: 0, Total: totalObjects, Message: "正在增量上传加密对象……"})

	// 2. 先上传缺失的数据块（Chunk），云端已存在则校验后去重跳过。
	for _, chunkID := range chunkIDs {
		uploaded, bytesSent, err := e.uploadObjectIfMissing(ctx, chunkID, true, opts.VerifyExistingCloudObjects)
		if err != nil {
			return nil, err
		}
		if uploaded {
			res.UploadedChunks++
			res.UploadedBytes += bytesSent
		} else {
			res.DeduplicatedChunks++
		}
		processedObjects++
		emitProgress(BackupProgress{
			Phase:              "uploading",
			Done:               processedObjects,
			Total:              totalObjects,
			UploadedFiles:      res.UploadedFiles,
			UploadedChunks:     res.UploadedChunks,
			DeduplicatedFiles:  res.DeduplicatedFiles,
			DeduplicatedChunks: res.DeduplicatedChunks,
			UploadedBytes:      res.UploadedBytes,
			Message:            "正在增量上传数据块……",
		})
	}

	// 3. 再上传缺失的文件元数据对象（File）。
	for _, fileID := range fileIDs {
		uploaded, bytesSent, err := e.uploadObjectIfMissing(ctx, fileID, false, opts.VerifyExistingCloudObjects)
		if err != nil {
			return nil, err
		}
		if uploaded {
			res.UploadedFiles++
			res.UploadedBytes += bytesSent
		} else {
			res.DeduplicatedFiles++
		}
		processedObjects++
		emitProgress(BackupProgress{
			Phase:              "uploading",
			Done:               processedObjects,
			Total:              totalObjects,
			UploadedFiles:      res.UploadedFiles,
			UploadedChunks:     res.UploadedChunks,
			DeduplicatedFiles:  res.DeduplicatedFiles,
			DeduplicatedChunks: res.DeduplicatedChunks,
			UploadedBytes:      res.UploadedBytes,
			Message:            "正在增量上传文件记录……",
		})
	}

	emitProgress(BackupProgress{
		Phase:              "publishing",
		Done:               totalObjects,
		Total:              totalObjects,
		UploadedFiles:      res.UploadedFiles,
		UploadedChunks:     res.UploadedChunks,
		DeduplicatedFiles:  res.DeduplicatedFiles,
		DeduplicatedChunks: res.DeduplicatedChunks,
		UploadedBytes:      res.UploadedBytes,
		Message:            "正在加密并发布快照清单……",
	})

	// 4. 对本地未加密的 Dejavu Index 进行额外 AES-256-GCM + AAD 认证加密后上传到 indexes/<indexID>。
	plainIndexBytes, err := json.Marshal(index)
	if err != nil {
		return nil, err
	}
	encIndexBytes, err := EncryptEnvelope(e.opts.MasterKey, e.opts.RepoID, "index", index.ID, plainIndexBytes)
	if err != nil {
		return nil, err
	}
	indexKey, err := CloudIndexKey(e.opts.RepoID, index.ID)
	if err != nil {
		return nil, err
	}
	indexExists, err := e.opts.Store.Exists(ctx, indexKey)
	if err != nil {
		return nil, err
	}
	var encIndexHash string
	if !indexExists {
		err = e.opts.Store.Put(ctx, indexKey, encIndexBytes, PutOptions{ForbidOverwrite: true})
		if err != nil && !errors.Is(err, ErrAlreadyExists) {
			return nil, err
		}
		if err == nil {
			res.UploadedBytes += int64(len(encIndexBytes))
			encIndexHash = sha256Hex(encIndexBytes)
		} else {
			existingEnc, getErr := e.opts.Store.Get(ctx, indexKey)
			if getErr != nil {
				return nil, getErr
			}
			encIndexHash = sha256Hex(existingEnc)
		}
	} else {
		existingEnc, getErr := e.opts.Store.Get(ctx, indexKey)
		if getErr != nil {
			return nil, getErr
		}
		existingPlain, decErr := DecryptEnvelope(e.opts.MasterKey, e.opts.RepoID, "index", index.ID, existingEnc)
		if decErr != nil {
			return nil, fmt.Errorf("%w: existing cloud index %s invalid: %v", ErrCorruptObject, index.ID, decErr)
		}
		if sha256Hex(existingPlain) != sha256Hex(plainIndexBytes) {
			return nil, fmt.Errorf("%w: existing cloud index %s content mismatch", ErrCorruptObject, index.ID)
		}
		encIndexHash = sha256Hex(existingEnc)
	}

	// 5. 最后加密并原子发布设备独立快照清单 snapshots/<deviceID>/<snapshotID>.json。
	manifest := &SnapshotManifest{
		Version:            FormatVersion,
		RepoID:             e.opts.RepoID,
		SnapshotID:         pending.SnapshotID,
		IndexID:            index.ID,
		DeviceID:           pending.DeviceID,
		DeviceName:         pending.DeviceName,
		DeviceOS:           pending.DeviceOS,
		CreatedAt:          pending.CreatedAt,
		Memo:               pending.Memo,
		FileCount:          res.FileCount,
		TotalSize:          res.TotalSize,
		UniqueChunkCount:   res.UniqueChunkCount,
		UploadedFiles:      res.UploadedFiles,
		UploadedChunks:     res.UploadedChunks,
		DeduplicatedFiles:  res.DeduplicatedFiles,
		DeduplicatedChunks: res.DeduplicatedChunks,
		UploadedBytes:      res.UploadedBytes,
		LastLANSyncAt:      pending.LastLANSyncAt,
		EncryptedIndexHash: encIndexHash,
		PlainIndexHash:     sha256Hex(plainIndexBytes),
	}
	plainManifest, err := json.Marshal(manifest)
	if err != nil {
		return nil, err
	}
	encManifest, err := EncryptEnvelope(e.opts.MasterKey, e.opts.RepoID, "snapshot", pending.DeviceID+"/"+pending.SnapshotID, plainManifest)
	if err != nil {
		return nil, err
	}
	snapKey, err := CloudSnapshotKey(e.opts.RepoID, pending.DeviceID, pending.SnapshotID)
	if err != nil {
		return nil, err
	}
	if err = e.opts.Store.Put(ctx, snapKey, encManifest, PutOptions{ForbidOverwrite: true}); err != nil {
		return nil, err
	}
	res.UploadedBytes += int64(len(encManifest))
	res.Manifest = manifest

	// 6. 发布完成后再更新本地状态，清除 pending 并记录最近已发布版本。
	st, err := e.LoadState()
	if err != nil {
		return nil, err
	}
	st.LastLocalIndexID = index.ID
	st.LastPublishedIndexID = index.ID
	st.LastPublishedSnapshotID = pending.SnapshotID
	st.LastPublishedAt = time.Now().UnixMilli()
	st.LastCheckedAt = st.LastPublishedAt
	st.Pending = nil
	if err = e.saveState(st); err != nil {
		return nil, err
	}
	return res, nil
}

// Backup 便捷执行两阶段备份（PrepareSnapshot -> UploadSnapshot）。
func (e *Engine) Backup(ctx context.Context, opts BackupOptions) (*BackupResult, error) {
	pending, skipped, resumed, err := e.PrepareSnapshot(ctx, opts)
	if err != nil {
		return nil, err
	}
	if skipped {
		st, _ := e.LoadState()
		return &BackupResult{
			Skipped:    true,
			IndexID:    st.LastPublishedIndexID,
			SnapshotID: st.LastPublishedSnapshotID,
		}, nil
	}
	res, err := e.UploadSnapshot(ctx, pending, opts)
	if err != nil {
		return nil, err
	}
	res.ResumedPending = resumed
	return res, nil
}

func (e *Engine) localObjectPath(objectID string) (string, error) {
	if !IsValidHex40(objectID) {
		return "", fmt.Errorf("%w: objectID %q", ErrInvalidID, objectID)
	}
	return filepath.Join(e.LocalRepoDir(), "objects", objectID[:2], objectID[2:]), nil
}

func (e *Engine) readLocalObject(objectID string) ([]byte, error) {
	p, err := e.localObjectPath(objectID)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: local object %s", ErrMissingObject, objectID)
	}
	if err != nil {
		return nil, err
	}
	return raw, nil
}

func (e *Engine) uploadObjectIfMissing(ctx context.Context, objectID string, isChunk bool, verifyCloud bool) (uploaded bool, bytesSent int64, err error) {
	key, err := CloudObjectKey(e.opts.RepoID, objectID)
	if err != nil {
		return false, 0, err
	}
	exists, err := e.opts.Store.Exists(ctx, key)
	if err != nil {
		return false, 0, err
	}
	if exists {
		if verifyCloud {
			cloudRaw, getErr := e.opts.Store.Get(ctx, key)
			if getErr != nil {
				return false, 0, getErr
			}
			if isChunk {
				if _, verr := VerifyChunkObject(e.opts.MasterKey, objectID, cloudRaw); verr != nil {
					return false, 0, fmt.Errorf("%w: cloud chunk %s corrupted: %v", ErrCorruptObject, objectID, verr)
				}
			} else {
				if _, verr := VerifyFileObject(e.opts.MasterKey, objectID, cloudRaw); verr != nil {
					return false, 0, fmt.Errorf("%w: cloud file %s corrupted: %v", ErrCorruptObject, objectID, verr)
				}
			}
		} else {
			meta, statErr := e.opts.Store.Stat(ctx, key)
			if statErr != nil {
				return false, 0, statErr
			}
			if meta.Size < 28 {
				return false, 0, fmt.Errorf("%w: cloud object %s truncated (%d bytes)", ErrCorruptObject, objectID, meta.Size)
			}
		}
		return false, 0, nil
	}

	raw, err := e.readLocalObject(objectID)
	if err != nil {
		return false, 0, err
	}
	err = e.opts.Store.Put(ctx, key, raw, PutOptions{ForbidOverwrite: true})
	if errors.Is(err, ErrAlreadyExists) {
		// 另一台设备并发上传了同内容对象，确认其非空后按去重处理。
		meta, statErr := e.opts.Store.Stat(ctx, key)
		if statErr != nil {
			return false, 0, statErr
		}
		if meta.Size < 28 {
			return false, 0, fmt.Errorf("%w: concurrent cloud object %s truncated", ErrCorruptObject, objectID)
		}
		return false, 0, nil
	}
	if err != nil {
		return false, 0, err
	}
	return true, int64(len(raw)), nil
}
