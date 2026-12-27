// SPDX-License-Identifier: AGPL-3.0-or-later
package backuprepo

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/siyuan-note/dejavu/entity"
)

// Both limits apply independently to each device. Zero disables a limit.
type RetentionPolicy struct {
	Days  int `json:"days"`
	Count int `json:"count"`
}
type RetentionRequest struct {
	Action     string `json:"action"`
	RepoID     string `json:"repoID"`
	DeviceID   string `json:"deviceID"`
	SnapshotID string `json:"snapshotID"`
	Days       int    `json:"days"`
	Count      int    `json:"count"`
}
type RetentionReport struct {
	RetentionPolicy
	Bytes        int64 `json:"bytes"`
	HistoryBytes int64 `json:"historyBytes"`
	Snapshots    int   `json:"snapshots"`
	Deleted      int   `json:"deleted"`
}

func (p RetentionPolicy) valid() bool {
	return p.Days >= 0 && p.Days <= 36500 && p.Count >= 0 && p.Count <= 10000
}

// ListSnapshots returns newest first. Never select the first snapshot of a device.
func retentionTargets(snaps []*SnapshotManifest, p RetentionPolicy, now time.Time) map[string]bool {
	targets := map[string]bool{}
	counts := map[string]int{}
	cutoff := now.Add(-time.Duration(p.Days) * 24 * time.Hour).UnixMilli()
	for _, s := range snaps {
		counts[s.DeviceID]++
		n := counts[s.DeviceID]
		if n > 1 && (p.Count > 0 && n > p.Count || p.Days > 0 && s.CreatedAt < cutoff) {
			targets[s.DeviceID+"/"+s.SnapshotID] = true
		}
	}
	return targets
}

// Register before listing. Concurrent readers/uploads can coexist. A cleaner
// cannot start while another operation is registered and vice versa.
// Unique keys avoid deleting another process's lease after a crash.
func beginVaultUse(ctx context.Context, store ObjectStore, repo string, exclusive bool) (func(), error) {
	root, err := repoPrefix(repo)
	if err != nil {
		return nil, err
	}
	prefix := root + "/maintenance/"
	mode := "use"
	if exclusive {
		mode = "clean"
	}
	name := fmt.Sprintf("%s%s-%d-%x", prefix, mode, time.Now().Unix(), rand.Text())
	// Refuse to install a blocking marker if the account cannot remove it.
	if exclusive {
		if err = store.Delete(ctx, name); err != nil {
			return nil, fmt.Errorf("无法确认 OSS 删除权限：%w", err)
		}
	}
	if err = store.Put(ctx, name, []byte("1"), PutOptions{ForbidOverwrite: true}); err != nil {
		return nil, err
	}
	release := func() {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = store.Delete(c, name)
	}
	entries, err := store.List(ctx, prefix)
	if err != nil {
		release()
		return nil, err
	}
	found := false
	for _, e := range entries {
		if e.Key == name {
			found = true
			continue
		}
		var started int64
		rel := strings.TrimPrefix(e.Key, prefix)
		kind, stamp, _ := strings.Cut(rel, "-")
		if kind != "clean" && kind != "use" {
			release()
			return nil, errors.New("发现未知仓库操作标记，已停止清理")
		}
		if _, parseErr := fmt.Sscanf(stamp, "%d-", &started); parseErr == nil && time.Since(time.Unix(started, 0)) > 24*time.Hour {
			_ = store.Delete(ctx, e.Key)
			continue
		}
		if exclusive || !strings.HasPrefix(rel, "use-") {
			release()
			return nil, errors.New("仓库正在备份、恢复或清理，请稍后重试")
		}
	}
	if !found {
		release()
		return nil, errors.New("无法确认仓库操作标记")
	}
	return release, nil
}

func readPolicy(ctx context.Context, store ObjectStore, repo string, key []byte, path string) (RetentionPolicy, error) {
	var p RetentionPolicy
	raw, err := store.Get(ctx, path)
	if errors.Is(err, ErrNotFound) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	plain, err := DecryptEnvelope(key, repo, "retention", "policy", raw)
	if err != nil {
		return p, err
	}
	if json.Unmarshal(plain, &p) != nil || !p.valid() {
		return p, ErrCorruptObject
	}
	return p, nil
}

func ManageRetention(ctx context.Context, store ObjectStore, repo string, key []byte, req RetentionRequest) (*RetentionReport, error) {
	root, err := repoPrefix(repo)
	if err != nil || repo != req.RepoID || len(key) != MasterKeySize {
		return nil, errors.New("仓库已切换或未解锁，请刷新")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	path := root + "/config/retention.json"
	if req.Action == "auto" {
		p, err := readPolicy(ctx, store, repo, key, path)
		if err != nil || p == (RetentionPolicy{}) {
			return &RetentionReport{}, err
		}
	}
	if req.Action != "inspect" && req.Action != "policy" {
		release, err := beginVaultUse(ctx, store, repo, true)
		if err != nil {
			return nil, err
		}
		defer release()
	}
	r := &RetentionReport{}
	if req.Action == "save" {
		p := RetentionPolicy{Days: req.Days, Count: req.Count}
		if !p.valid() {
			return nil, errors.New("保留天数或份数超出范围")
		}
		plain, _ := json.Marshal(p)
		raw, err := EncryptEnvelope(key, repo, "retention", "policy", plain)
		if err != nil {
			return nil, err
		}
		r.RetentionPolicy = p
		return r, store.Put(ctx, path, raw, PutOptions{})
	}
	r.RetentionPolicy, err = readPolicy(ctx, store, repo, key, path)
	if err != nil || req.Action == "policy" {
		return r, err
	}
	snaps, err := ListSnapshots(ctx, store, repo, key)
	if err != nil {
		return nil, err
	}
	r.Snapshots = len(snaps)
	history := retentionTargets(snaps, RetentionPolicy{Count: 1}, time.Now())
	var targets map[string]bool
	switch req.Action {
	case "inspect":
		targets = history
	case "delete":
		id := req.DeviceID + "/" + req.SnapshotID
		if !IsValidSafeID(req.DeviceID) || !IsValidSafeID(req.SnapshotID) || !history[id] {
			return nil, errors.New("快照不存在或为该设备最新备份，已阻止删除")
		}
		targets = map[string]bool{id: true}
	case "auto":
		targets = retentionTargets(snaps, r.RetentionPolicy, time.Now())
		if len(targets) == 0 {
			return r, nil
		}
	default:
		return nil, errors.New("未知备份管理操作")
	}
	items, err := store.List(ctx, root+"/")
	if err != nil {
		return nil, err
	}
	sizes := map[string]int64{}
	for _, item := range items {
		if strings.HasPrefix(item.Key, root+"/maintenance/") {
			continue
		}
		sizes[item.Key] = item.Size
		r.Bytes += item.Size
	}
	// Only reclaim objects reachable from selected snapshots. Never sweep unrelated
	// objects, unfinished uploads, the sync repository or future object types.
	keep := map[string]bool{}
	remove := map[string]bool{}
	manifests := []string{}
	files := map[string]*entity.File{}
	verified := map[string]int64{}
	for _, s := range snaps {
		if s.CreatedAt <= 0 {
			return nil, ErrCorruptObject
		}
		deleting := targets[s.DeviceID+"/"+s.SnapshotID]
		refs := keep
		if deleting {
			refs = remove
		}
		manifest, _ := CloudSnapshotKey(repo, s.DeviceID, s.SnapshotID)
		if deleting {
			manifests = append(manifests, manifest)
			r.HistoryBytes += sizes[manifest]
		}
		idx, err := loadSnapshotIndex(ctx, store, repo, key, s)
		if err != nil {
			return nil, err
		}
		indexPath, _ := CloudIndexKey(repo, s.IndexID)
		refs[indexPath] = true
		paths := map[string]bool{}
		for _, id := range idx.Files {
			filePath, err := CloudObjectKey(repo, id)
			if err != nil {
				return nil, err
			}
			refs[filePath] = true
			f := files[id]
			if f == nil {
				data, err := store.Get(ctx, filePath)
				if err != nil {
					return nil, err
				}
				f, err = VerifyFileObject(key, id, data)
				if err != nil {
					return nil, err
				}
				files[id] = f
			}
			if paths[f.Path] {
				return nil, ErrCorruptObject
			}
			paths[f.Path] = true
			var total int64
			verify := req.Action != "inspect" && !history[s.DeviceID+"/"+s.SnapshotID]
			for _, chunk := range f.Chunks {
				chunkPath, err := CloudObjectKey(repo, chunk)
				if err != nil {
					return nil, err
				}
				refs[chunkPath] = true
				if !deleting && sizes[chunkPath] <= 0 {
					return nil, ErrMissingObject
				}
				if verify {
					size, ok := verified[chunk]
					if !ok {
						raw, err := store.Get(ctx, chunkPath)
						if err != nil {
							return nil, err
						}
						size, err = VerifyChunkObject(key, chunk, raw)
						if err != nil {
							return nil, err
						}
						verified[chunk] = size
					}
					total += size
				}
			}
			if verify && total != f.Size {
				return nil, ErrCorruptObject
			}
		}
	}
	for k := range remove {
		if keep[k] {
			delete(remove, k)
		} else {
			r.HistoryBytes += sizes[k]
		}
	}
	if req.Action == "inspect" {
		return r, nil
	}
	// Unpublish first. A failed delete can leave unused bytes, never a published
	// snapshot pointing to a removed object.
	for _, k := range manifests {
		if err := store.Delete(ctx, k); err != nil {
			return nil, err
		}
		r.Deleted++
	}
	for k := range remove {
		if err := store.Delete(ctx, k); err != nil {
			return nil, fmt.Errorf("快照已移除，部分空间未释放：%w", err)
		}
	}
	return r, nil
}

func (e *Engine) AutoRetention(ctx context.Context) string {
	if iso, err := ReadLANIsolation(e.opts.WorkspaceDir); err != nil || iso != nil {
		return "恢复隔离期间已暂停清理"
	}
	r, err := ManageRetention(ctx, e.opts.Store, e.opts.RepoID, e.opts.MasterKey, RetentionRequest{Action: "auto", RepoID: e.opts.RepoID})
	if err != nil {
		return "自动清理未完成：" + err.Error()
	}
	if r.Deleted > 0 {
		return fmt.Sprintf("已自动清理 %d 份历史备份", r.Deleted)
	}
	return ""
}
