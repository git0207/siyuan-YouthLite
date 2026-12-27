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
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/siyuan-note/dejavu"
	"github.com/siyuan-note/dejavu/entity"
	"github.com/siyuan-note/eventbus"
)

// ListSnapshots 列举并解密云端所有设备的快照清单，按创建时间降序排列。
func ListSnapshots(ctx context.Context, store ObjectStore, repoID string, masterKey []byte) ([]*SnapshotManifest, error) {
	if store == nil {
		return nil, errors.New("object store is nil")
	}
	if len(masterKey) != MasterKeySize {
		return nil, fmt.Errorf("master key must be %d bytes", MasterKeySize)
	}
	prefix, err := CloudSnapshotsPrefix(repoID)
	if err != nil {
		return nil, err
	}
	items, err := store.List(ctx, prefix)
	if err != nil {
		return nil, err
	}
	var manifests []*SnapshotManifest
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rel := strings.TrimPrefix(item.Key, prefix)
		parts := strings.Split(rel, "/")
		if len(parts) != 2 || !strings.HasSuffix(parts[1], ".json") {
			return nil, fmt.Errorf("%w: unexpected snapshot key %q", ErrCorruptObject, item.Key)
		}
		deviceID := parts[0]
		snapshotID := strings.TrimSuffix(parts[1], ".json")
		if !IsValidSafeID(deviceID) || !IsValidSafeID(snapshotID) {
			return nil, fmt.Errorf("%w: invalid snapshot key %q", ErrCorruptObject, item.Key)
		}
		raw, err := store.Get(ctx, item.Key)
		if err != nil {
			return nil, err
		}
		plain, err := DecryptEnvelope(masterKey, repoID, "snapshot", deviceID+"/"+snapshotID, raw)
		if err != nil {
			return nil, fmt.Errorf("%w: decrypt snapshot %s/%s: %v", ErrCorruptObject, deviceID, snapshotID, err)
		}
		var m SnapshotManifest
		if err := json.Unmarshal(plain, &m); err != nil {
			return nil, fmt.Errorf("%w: unmarshal snapshot %s/%s: %v", ErrCorruptObject, deviceID, snapshotID, err)
		}
		if m.Version != FormatVersion || m.RepoID != repoID || m.DeviceID != deviceID || m.SnapshotID != snapshotID || !IsValidHex40(m.IndexID) {
			return nil, fmt.Errorf("%w: snapshot manifest identity mismatch %s/%s", ErrCorruptObject, deviceID, snapshotID)
		}
		manifests = append(manifests, &m)
	}
	sort.Slice(manifests, func(i, j int) bool {
		if manifests[i].CreatedAt == manifests[j].CreatedAt {
			return manifests[i].SnapshotID > manifests[j].SnapshotID
		}
		return manifests[i].CreatedAt > manifests[j].CreatedAt
	})
	return manifests, nil
}

// RestoreProgress 描述隔离恢复过程中的实时阶段与下载校验进度。
type RestoreProgress struct {
	Phase           string `json:"phase"`           // preflight / downloading / checkout / verifying / finalizing / completed / failed
	Done            int    `json:"done"`            // 当前阶段已完成对象数
	Total           int    `json:"total"`           // 当前阶段总对象数
	DownloadedBytes int64  `json:"downloadedBytes"` // 累计下载加密对象字节数
	Message         string `json:"message,omitempty"`
}

// RestoreOptions 指定隔离完整恢复所需的全部参数。
// MasterKey、Passphrase 和 RecoveryKey 任选其一提供；目标工作空间必须不存在或为空目录。
type RestoreOptions struct {
	Store              ObjectStore
	RepoID             string
	DeviceID           string
	SnapshotID         string
	MasterKey          []byte
	Passphrase         string
	RecoveryKey        string
	TargetWorkspaceDir string
	OnProgress         func(RestoreProgress)
	// DiskSpaceFn 可选覆盖磁盘可用空间探测函数，便于测试确定性注入磁盘不足。
	DiskSpaceFn func(dir string) (uint64, error)
}

// RestoreResult 汇总隔离恢复验证结果。
type RestoreResult struct {
	TargetWorkspaceDir string            `json:"targetWorkspaceDir"`
	Manifest           *SnapshotManifest `json:"manifest"`
	RestoredFiles      int               `json:"restoredFiles"`
	RestoredBytes      int64             `json:"restoredBytes"`
	DownloadedObjects  int               `json:"downloadedObjects"`
	DownloadedBytes    int64             `json:"downloadedBytes"`
	LANIsolated        bool              `json:"lanIsolated"`
}

// RestoreWorkspace 在完全不依赖原工作空间及原本地仓库的前提下，将指定历史快照恢复到全新隔离目录。
// 全流程采用临时暂存目录 -> 下载并逐块解密校验 -> Dejavu.Checkout -> 落盘复核 -> 写入 同步隔离标记 -> 原子切换。
// 任意阶段失败或中断均自动清理暂存目录，不产生半成品工作空间，不影响正式工作空间。
func RestoreWorkspace(ctx context.Context, opts RestoreOptions) (*RestoreResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if opts.Store == nil {
		return nil, errors.New("object store is nil")
	}
	if !IsValidSafeID(opts.RepoID) || !IsValidSafeID(opts.DeviceID) || !IsValidSafeID(opts.SnapshotID) {
		return nil, fmt.Errorf("%w: invalid restore identifiers", ErrInvalidID)
	}
	if strings.TrimSpace(opts.TargetWorkspaceDir) == "" {
		return nil, errors.New("target workspace directory is required")
	}
	targetAbs, err := filepath.Abs(opts.TargetWorkspaceDir)
	if err != nil {
		return nil, err
	}
	if err = ensureTargetEmptyOrMissing(targetAbs); err != nil {
		return nil, err
	}

	emit := func(p RestoreProgress) {
		if opts.OnProgress != nil {
			opts.OnProgress(p)
		}
	}
	emit(RestoreProgress{Phase: "preflight", Message: "正在核对恢复凭据、快照清单与目标磁盘空间……"})

	// 1. 加载云端 vault.json 并使用本机主密钥、恢复密码或离线恢复密钥验证 32 字节主密钥。
	vaultCfg, err := LoadVaultConfig(ctx, opts.Store, opts.RepoID)
	if err != nil {
		return nil, err
	}
	var masterKey []byte
	switch {
	case len(opts.MasterKey) == MasterKeySize:
		if masterKeyCheckHash(vaultCfg.RepoID, opts.MasterKey) != vaultCfg.MasterKeyCheckHash {
			return nil, ErrInvalidCredentials
		}
		masterKey = append([]byte(nil), opts.MasterKey...)
	case opts.RecoveryKey != "":
		masterKey, err = UnlockWithRecoveryKey(vaultCfg, opts.RecoveryKey)
	case opts.Passphrase != "":
		masterKey, err = UnlockWithPassphrase(vaultCfg, opts.Passphrase)
	default:
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, 12*time.Hour)
	defer cancel()
	release, err := beginVaultUse(ctx, opts.Store, opts.RepoID, false)
	if err != nil {
		return nil, err
	}
	defer release()

	// 2. 下载并认证解密目标快照清单。
	snapKey, err := CloudSnapshotKey(opts.RepoID, opts.DeviceID, opts.SnapshotID)
	if err != nil {
		return nil, err
	}
	encManifest, err := opts.Store.Get(ctx, snapKey)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, fmt.Errorf("%w: snapshot %s/%s", ErrMissingObject, opts.DeviceID, opts.SnapshotID)
		}
		return nil, err
	}
	plainManifest, err := DecryptEnvelope(masterKey, opts.RepoID, "snapshot", opts.DeviceID+"/"+opts.SnapshotID, encManifest)
	if err != nil {
		return nil, err
	}
	var manifest SnapshotManifest
	if err = json.Unmarshal(plainManifest, &manifest); err != nil {
		return nil, fmt.Errorf("%w: unmarshal snapshot manifest: %v", ErrCorruptObject, err)
	}
	if manifest.Version != FormatVersion || manifest.RepoID != opts.RepoID ||
		manifest.DeviceID != opts.DeviceID || manifest.SnapshotID != opts.SnapshotID || !IsValidHex40(manifest.IndexID) {
		return nil, fmt.Errorf("%w: snapshot manifest metadata mismatch", ErrCorruptObject)
	}

	// 3. 下载并认证解密快照索引，核对哈希和密钥校验值。
	index, err := loadSnapshotIndex(ctx, opts.Store, opts.RepoID, masterKey, &manifest)
	if err != nil {
		return nil, err
	}

	// 4. 目标卷可用空间预检（暂存仓库对象 + 还原数据 + SQLite 重建余量，至少需要 2*TotalSize + 32 MiB）。
	parentDir := filepath.Dir(targetAbs)
	if err = os.MkdirAll(parentDir, 0755); err != nil {
		return nil, err
	}
	diskSpaceFn := opts.DiskSpaceFn
	if diskSpaceFn == nil {
		diskSpaceFn = AvailableDiskBytes
	}
	requiredBytes := uint64(max(0, manifest.TotalSize))*2 + 32*1024*1024
	if freeBytes, diskErr := diskSpaceFn(parentDir); diskErr == nil && freeBytes < requiredBytes {
		return nil, fmt.Errorf("%w（需要至少 %d MiB，当前可用 %d MiB）",
			ErrInsufficientDiskSpace, (requiredBytes+1024*1024-1)/(1024*1024), freeBytes/(1024*1024))
	}

	// 在目标父目录创建同卷临时暂存目录，失败时自动彻底清除。
	stagingDir, err := os.MkdirTemp(parentDir, ".restore-staging-*")
	if err != nil {
		return nil, err
	}
	cleanupStaging := true
	defer func() {
		if cleanupStaging {
			_ = os.RemoveAll(stagingDir)
		}
	}()

	stagingDataDir := filepath.Join(stagingDir, "data")
	stagingRepoDir := filepath.Join(stagingDir, "restore-repo")
	stagingHistoryDir := filepath.Join(stagingDir, "restore-history")
	stagingTempDir := filepath.Join(stagingDir, "restore-temp")
	for _, dir := range []string{stagingDataDir, stagingRepoDir, stagingHistoryDir, stagingTempDir} {
		if err = os.MkdirAll(dir, 0755); err != nil {
			return nil, err
		}
	}

	// 5. 下载并逐个解密校验 File 元数据与 Chunk 数据块，全部通过后再写入临时 Dejavu 仓库。
	downloadedObjects := 0
	var downloadedBytes int64
	totalEstimatedObjects := len(index.Files) + max(manifest.UniqueChunkCount, len(index.Files))
	emit(RestoreProgress{Phase: "downloading", Done: 0, Total: totalEstimatedObjects, Message: "正在从云端下载并逐块校验加密数据……"})

	seenFile := make(map[string]bool, len(index.Files))
	seenPath := make(map[string]bool, len(index.Files))
	expectedFiles := make([]*entity.File, 0, len(index.Files))
	chunkSizes := make(map[string]int64)

	for _, fileID := range index.Files {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		if seenFile[fileID] {
			return nil, fmt.Errorf("%w: duplicate file ID %s in index", ErrCorruptObject, fileID)
		}
		seenFile[fileID] = true

		fileObjKey, err := CloudObjectKey(opts.RepoID, fileID)
		if err != nil {
			return nil, err
		}
		rawFile, err := opts.Store.Get(ctx, fileObjKey)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return nil, fmt.Errorf("%w: file object %s", ErrMissingObject, fileID)
			}
			return nil, err
		}
		downloadedObjects++
		downloadedBytes += int64(len(rawFile))
		fileObj, err := VerifyFileObject(masterKey, fileID, rawFile)
		if err != nil {
			return nil, err
		}
		if seenPath[fileObj.Path] {
			return nil, fmt.Errorf("%w: duplicate file path %q in index", ErrCorruptObject, fileObj.Path)
		}
		seenPath[fileObj.Path] = true

		if err = writeRepoObject(stagingRepoDir, fileID, rawFile); err != nil {
			return nil, err
		}
		emit(RestoreProgress{Phase: "downloading", Done: downloadedObjects, Total: max(totalEstimatedObjects, downloadedObjects), DownloadedBytes: downloadedBytes, Message: "正在下载并校验文件元数据……"})

		var chunkSum int64
		for _, chunkID := range fileObj.Chunks {
			sz, alreadyDownloaded := chunkSizes[chunkID]
			if !alreadyDownloaded {
				chunkKey, err := CloudObjectKey(opts.RepoID, chunkID)
				if err != nil {
					return nil, err
				}
				rawChunk, err := opts.Store.Get(ctx, chunkKey)
				if err != nil {
					if errors.Is(err, ErrNotFound) {
						return nil, fmt.Errorf("%w: chunk object %s for %s", ErrMissingObject, chunkID, fileObj.Path)
					}
					return nil, err
				}
				downloadedObjects++
				downloadedBytes += int64(len(rawChunk))
				sz, err = VerifyChunkObject(masterKey, chunkID, rawChunk)
				if err != nil {
					return nil, err
				}
				if err = writeRepoObject(stagingRepoDir, chunkID, rawChunk); err != nil {
					return nil, err
				}
				chunkSizes[chunkID] = sz
				emit(RestoreProgress{Phase: "downloading", Done: downloadedObjects, Total: max(totalEstimatedObjects, downloadedObjects), DownloadedBytes: downloadedBytes, Message: "正在下载并校验加密数据块……"})
			}
			chunkSum += sz
		}
		if chunkSum != fileObj.Size {
			return nil, fmt.Errorf("%w: chunk size sum mismatch for %s (got=%d want=%d)", ErrCorruptObject, fileObj.Path, chunkSum, fileObj.Size)
		}
		expectedFiles = append(expectedFiles, fileObj)
	}

	// 6. 调用 Dejavu 原生 Checkout 将已校验快照还原到空 data 目录。
	emit(RestoreProgress{Phase: "checkout", Done: downloadedObjects, Total: downloadedObjects, DownloadedBytes: downloadedBytes, Message: "正在将已校验快照检出到隔离数据目录……"})
	tempRepo, err := dejavu.NewRepoWithOptions(dejavu.Options{
		DataPath:             stagingDataDir,
		RepoPath:             stagingRepoDir,
		HistoryPath:          stagingHistoryDir,
		TempPath:             stagingTempDir,
		DeviceID:             "restore-" + opts.DeviceID,
		DeviceName:           "restore",
		DeviceOS:             "restore",
		AESKey:               masterKey,
		IgnoreLines:          BackupIgnoreLines(),
		IgnoreRulePath:       "",
		HiddenDirectoryNames: []string{".siyuan"},
		PathFilter: func(info os.FileInfo, abs string) (bool, error) {
			return BackupPathFilter(stagingDataDir, info, abs)
		},
	})
	if err != nil {
		return nil, err
	}
	if err = tempRepo.PutIndex(index); err != nil {
		return nil, err
	}
	silentCtx := map[string]interface{}{eventbus.CtxPushMsg: eventbus.CtxPushMsgToNone}
	if _, _, err = tempRepo.Checkout(index.ID, silentCtx); err != nil {
		return nil, err
	}

	// 7. 落盘复核：确认每个目标文件均已存在且字节数与元数据完全一致。
	emit(RestoreProgress{Phase: "verifying", Done: 0, Total: len(expectedFiles), DownloadedBytes: downloadedBytes, Message: "正在复核已恢复文件的完整性……"})
	var restoredBytes int64
	for i, f := range expectedFiles {
		abs := filepath.Join(stagingDataDir, filepath.FromSlash(strings.TrimPrefix(f.Path, "/")))
		info, statErr := os.Stat(abs)
		if statErr != nil {
			return nil, fmt.Errorf("%w: restored file missing %s: %v", ErrCorruptObject, f.Path, statErr)
		}
		if info.IsDir() || info.Size() != f.Size {
			return nil, fmt.Errorf("%w: restored file size mismatch %s got=%d want=%d", ErrCorruptObject, f.Path, info.Size(), f.Size)
		}
		restoredBytes += info.Size()
		emit(RestoreProgress{Phase: "verifying", Done: i + 1, Total: len(expectedFiles), DownloadedBytes: downloadedBytes, Message: "正在复核已恢复文件的完整性……"})
	}

	// 8. 清理临时还原仓库，并在切换前写入持久化工作空间级同步隔离标记。
	emit(RestoreProgress{Phase: "finalizing", Done: len(expectedFiles), Total: len(expectedFiles), DownloadedBytes: downloadedBytes, Message: "正在写入同步隔离标记并完成切换……"})
	for _, tmpSub := range []string{stagingRepoDir, stagingHistoryDir, stagingTempDir} {
		if err = os.RemoveAll(tmpSub); err != nil {
			return nil, err
		}
	}
	if err = MarkLANIsolated(stagingDir, LANIsolationState{
		Version:          FormatVersion,
		Isolated:         true,
		SourceRepoID:     opts.RepoID,
		SourceDeviceID:   opts.DeviceID,
		SourceSnapshotID: opts.SnapshotID,
		SourceIndexID:    manifest.IndexID,
		RestoredAt:       time.Now().UnixMilli(),
		Reason:           "restored_from_cloud_backup",
	}); err != nil {
		return nil, err
	}

	// 9. 原子切换到最终目标工作空间目录。
	if _, statErr := os.Stat(targetAbs); statErr == nil {
		// 目标已存在但为空目录时先移除再重命名。
		if err = os.Remove(targetAbs); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrTargetNotEmpty, err)
		}
	}
	if err = os.Rename(stagingDir, targetAbs); err != nil {
		return nil, err
	}
	cleanupStaging = false
	emit(RestoreProgress{Phase: "completed", Done: len(expectedFiles), Total: len(expectedFiles), DownloadedBytes: downloadedBytes, Message: "隔离恢复完成，新工作空间已自动隔离双向同步。"})

	return &RestoreResult{
		TargetWorkspaceDir: targetAbs,
		Manifest:           &manifest,
		RestoredFiles:      len(expectedFiles),
		RestoredBytes:      restoredBytes,
		DownloadedObjects:  downloadedObjects,
		DownloadedBytes:    downloadedBytes,
		LANIsolated:        true,
	}, nil
}

func ensureTargetEmptyOrMissing(targetAbs string) error {
	info, err := os.Stat(targetAbs)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return ErrTargetNotEmpty
	}
	entries, err := os.ReadDir(targetAbs)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return ErrTargetNotEmpty
	}
	return nil
}

func writeRepoObject(repoDir, objectID string, raw []byte) error {
	if !IsValidHex40(objectID) {
		return fmt.Errorf("%w: objectID %q", ErrInvalidID, objectID)
	}
	target := filepath.Join(repoDir, "objects", objectID[:2], objectID[2:])
	return writeFileAtomic(target, raw, 0644)
}

func loadSnapshotIndex(ctx context.Context, store ObjectStore, repoID string, masterKey []byte, manifest *SnapshotManifest) (*entity.Index, error) {
	indexKey, err := CloudIndexKey(repoID, manifest.IndexID)
	if err != nil {
		return nil, err
	}
	encIndex, err := store.Get(ctx, indexKey)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, fmt.Errorf("%w: index %s", ErrMissingObject, manifest.IndexID)
		}
		return nil, err
	}
	if manifest.EncryptedIndexHash != "" && sha256Hex(encIndex) != manifest.EncryptedIndexHash {
		return nil, fmt.Errorf("%w: encrypted index hash mismatch", ErrCorruptObject)
	}
	plainIndex, err := DecryptEnvelope(masterKey, repoID, "index", manifest.IndexID, encIndex)
	if err != nil {
		return nil, err
	}
	if manifest.PlainIndexHash != "" && sha256Hex(plainIndex) != manifest.PlainIndexHash {
		return nil, fmt.Errorf("%w: plain index hash mismatch", ErrCorruptObject)
	}
	var index entity.Index
	if err = json.Unmarshal(plainIndex, &index); err != nil {
		return nil, fmt.Errorf("%w: unmarshal index: %v", ErrCorruptObject, err)
	}
	if index.ID != manifest.IndexID || !index.VerifyAESKey(masterKey) || len(index.Files) == 0 || index.Count != len(index.Files) {
		return nil, fmt.Errorf("%w: index %s failed integrity check", ErrCorruptObject, manifest.IndexID)
	}
	if manifest.FileCount != len(index.Files) || manifest.TotalSize != index.Size {
		return nil, fmt.Errorf("%w: manifest count/size disagrees with index", ErrCorruptObject)
	}

	return &index, nil
}
