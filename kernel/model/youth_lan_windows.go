// SPDX-License-Identifier: AGPL-3.0-or-later

package model

import (
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/siyuan-note/dejavu"
	"github.com/siyuan-note/dejavu/cloud"
	"github.com/siyuan-note/siyuan/kernel/lanrepo"
	"github.com/siyuan-note/siyuan/kernel/util"
)

type LANResult struct {
	Upserts, Removes             int
	Conflicts                    []string
	Uploaded, Downloaded         int64
	UploadChunks, DownloadChunks int
}

// SyncLANWorkspace 由持有工作空间独占锁的 Windows 命令调用，独立于本地快照和账号同步。
func SyncLANWorkspace(pair string) (result LANResult, err error) {
	if util.WorkspaceLock == nil || !util.WorkspaceLock.Locked() {
		return result, errors.New("exclusive workspace lock required")
	}
	if Conf.LoadSync().Enabled || Conf.LoadSync().AssetDownloadMode == 1 {
		return result, errors.New("LAN sync requires cloud sync off and fully downloaded assets")
	}
	if err = checkDataImportRecovery(); err != nil {
		return
	}
	ignore, err := loadSyncIgnoreLines()
	if err != nil {
		return
	}
	// 首版只传笔记、附件和关联数据，不在两台设备之间分发可执行扩展或界面包。
	ignore = append(ignore, "/plugins/**", "/widgets/**", "/themes/**", "/icons/**", "/storage/petal/**", "/storage/snippets/**")
	root := filepath.Join(util.WorkspaceDir, "lan-repo")
	err = lanrepo.WithStore(pair, root, func(path string, key []byte, backend cloud.Cloud) error {
		system := Conf.System.Load()
		repo, e := dejavu.NewRepoWithOptions(dejavu.Options{
			DataPath: util.DataDir, RepoPath: path, HistoryPath: util.HistoryDir, TempPath: util.TempDir,
			DeviceID: system.ID, DeviceName: system.Name, DeviceOS: system.OS,
			AESKey: key, Cloud: backend, IgnoreLines: ignore, IgnoreRulePath: syncIgnoreRulePath,
			HiddenDirectoryNames: []string{".siyuan"}, PreferCanonicalPathsOnDownload: true,
			PathFilter: func(info os.FileInfo, abs string) (bool, error) { return syncPathFilter(util.DataDir, info, abs) },
		})
		if e != nil {
			return e
		}
		repo.SetCheckoutHooks(documentAddressingCheckoutHooks(repo))
		if e = repo.ConfigureAssetDownloads(false, filepath.Join(root, "asset-state"), "lan"); e != nil {
			return e
		}
		FlushTxQueue()
		if e = processAssetDownloadRecovery(repo, true); e != nil {
			return e
		}
		start := time.Now()
		if _, e = repo.Index("[Sync] LAN", true, nil); e != nil {
			return e
		}
		changes, stat, e := repo.Sync(nil)
		if e != nil {
			return e
		}
		result = LANResult{Upserts: len(changes.Upserts), Removes: len(changes.Removes), Conflicts: changes.ConflictPaths(),
			Uploaded: stat.UploadBytes, Downloaded: stat.DownloadBytes, UploadChunks: stat.UploadChunkCount, DownloadChunks: stat.DownloadChunkCount}
		processSyncMergeResult(false, true, changes, stat, "lan", time.Since(start), true, nil)
		id, _, e := repo.AssetDownloadChanges()
		if e != nil || id == "" {
			return e
		}
		return repo.AcknowledgeAssetDownloadChanges(id)
	})
	return
}
