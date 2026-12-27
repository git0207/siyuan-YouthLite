// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/88250/gulu"
	"github.com/siyuan-note/dejavu"
	"github.com/siyuan-note/dejavu/cloud"
	"github.com/siyuan-note/dejavu/entity"
	"github.com/siyuan-note/eventbus"
	"github.com/siyuan-note/logging"
	"github.com/siyuan-note/siyuan/kernel/backuprepo"
	"github.com/siyuan-note/siyuan/kernel/ledgermerge"
	"github.com/siyuan-note/siyuan/kernel/util"
)

const (
	ossSyncRepoDirName = "oss-sync-repo"
	ossSyncMaxRetries  = 3
)

// OSSSyncOptions 定义一次阿里云 OSS 加密双向同步所需的内存参数（不落盘凭据）。
type OSSSyncOptions struct {
	Store           backuprepo.ObjectStore
	RepoID          string
	MasterKey       []byte
	DeviceID        string
	DeviceName      string
	DeviceOS        string
	Decisions       []string
	WorkspaceDir    string // 可选覆盖；为空时默认使用 util.WorkspaceDir
	SkipLiveRefresh bool   // 单元测试隔离运行时设为 true，跳过在线索引/前端广播
}

// OSSSyncResult 描述一次阿里云 OSS 双向同步的合并、流量与账本冲突结果。
type OSSSyncResult struct {
	Upserts        int      `json:"Upserts"`
	Removes        int      `json:"Removes"`
	Conflicts      []string `json:"Conflicts,omitempty"`
	Uploaded       int64    `json:"Uploaded"`
	Downloaded     int64    `json:"Downloaded"`
	UploadChunks   int      `json:"UploadChunks"`
	DownloadChunks int      `json:"DownloadChunks"`
	HeadSeq        int      `json:"HeadSeq"`
	HeadIndexID    string   `json:"HeadIndexID,omitempty"`
	RetryCount     int      `json:"RetryCount,omitempty"`
	ledgermerge.LedgerPlan
}

// OSSSyncLocalState 持久化本工作空间已同步到的云端单调序列号，供轻量化轮询仅发 1 次 HEAD 请求。
type OSSSyncLocalState struct {
	RepoID      string `json:"repoID"`
	HeadSeq     int    `json:"headSeq"`
	HeadIndexID string `json:"headIndexID,omitempty"`
	LastSyncAt  int64  `json:"lastSyncAt,omitempty"`
}

func ossSyncRootDir(workspaceDir string) string {
	return filepath.Join(workspaceDir, ossSyncRepoDirName)
}

func ossVaultRoot(workspaceDir, repoID string) string {
	return backuprepo.LocalVaultDir(ossSyncRootDir(workspaceDir), "state.json", repoID)
}

func readOSSSyncLocalState(workspaceDir, repoID string) *OSSSyncLocalState {
	if workspaceDir == "" {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(ossVaultRoot(workspaceDir, repoID), "state.json"))
	if err != nil {
		return nil
	}
	var st OSSSyncLocalState
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil
	}
	return &st
}

func writeOSSSyncLocalState(root string, st OSSSyncLocalState) error {
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return gulu.File.WriteFileSafer(filepath.Join(root, "state.json"), raw, 0600)
}

func verifyOSSSyncBinding(root, repoID string, masterKey []byte) error {
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	binding := filepath.Join(root, "binding")
	h := sha256.New()
	h.Write([]byte("youthlite-oss-sync:v1:binding:"))
	h.Write([]byte(repoID))
	h.Write([]byte(":"))
	h.Write(masterKey)
	want := hex.EncodeToString(h.Sum(nil))
	prev, err := os.ReadFile(binding)
	if errors.Is(err, os.ErrNotExist) {
		return gulu.File.WriteFileSafer(binding, []byte(want), 0600)
	}
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(prev)) != want {
		return errors.New("当前工作空间已绑定到另一个 OSS 同步仓库，禁止混用以免覆盖笔记")
	}
	return nil
}

// CheckOSSSyncRemoteUpdate 以最小请求数检测云端 OSS 同步仓库是否有新提交（无更新时仅发 1 次 HEAD 请求）。
func CheckOSSSyncRemoteUpdate(ctx context.Context, store backuprepo.ObjectStore, repoID string, masterKey []byte, workspaceDir string) (localSeq, remoteSeq int, changed bool, err error) {
	if workspaceDir == "" {
		workspaceDir = util.WorkspaceDir
	}
	localSt := readOSSSyncLocalState(workspaceDir, repoID)
	if localSt != nil && localSt.RepoID == repoID {
		localSeq = localSt.HeadSeq
	}
	cloudBackend, err := backuprepo.NewOSSSyncCloud(backuprepo.OSSSyncCloudOptions{
		Store:          store,
		RepoID:         repoID,
		RepoPath:       filepath.Join(ossVaultRoot(workspaceDir, repoID), "repo"),
		MasterKey:      masterKey,
		InitialHeadSeq: localSeq,
	})
	if err != nil {
		return 0, 0, false, err
	}
	remoteSeq, changed, err = cloudBackend.HasRemoteUpdate(ctx, localSeq)
	return localSeq, remoteSeq, changed, err
}

// SyncOSSWorkspaceInProcess 在运行中的桌面/移动端内核内串行执行一次阿里云 OSS 双向加密同步。
func SyncOSSWorkspaceInProcess(ctx context.Context, opts OSSSyncOptions) (result OSSSyncResult, err error) {
	lockSync()
	defer unlockSync()
	defer logging.Recover()
	return SyncOSSWorkspaceCore(ctx, opts)
}

// SyncOSSWorkspaceCore 执行一次阿里云 OSS 加密双向同步（调用方需已持有同步串行锁或处于隔离测试环境）。
// 支持：
//   - 恢复副本云端同步隔离保护；
//   - 无 DeleteObject 权限的原子 CAS 提交与自动并发冲突重试；
//   - 复用 ledgermerge.PrepareLedgers 的多维表格账本按行合并与三版本冲突选择。
func SyncOSSWorkspaceCore(ctx context.Context, opts OSSSyncOptions) (result OSSSyncResult, err error) {
	wsDir := strings.TrimSpace(opts.WorkspaceDir)
	if wsDir == "" {
		wsDir = util.WorkspaceDir
	}
	if wsDir == "" {
		return result, errors.New("工作空间未初始化")
	}
	dataDir := filepath.Join(wsDir, "data")
	historyDir := filepath.Join(wsDir, "history")
	tempDir := filepath.Join(wsDir, "temp")
	if wsDir == util.WorkspaceDir && util.DataDir != "" {
		dataDir = util.DataDir
		if util.HistoryDir != "" {
			historyDir = util.HistoryDir
		}
		if util.TempDir != "" {
			tempDir = util.TempDir
		}
	}

	if err = backuprepo.CheckLANAllowed(wsDir); err != nil {
		return result, errors.New("当前工作空间来自云端恢复副本，已隔离自动与手动双向同步；请核对数据并明确解除隔离后再同步")
	}
	if !opts.SkipLiveRefresh && Conf != nil {
		if Conf.LoadSync().Enabled || Conf.LoadSync().AssetDownloadMode == 1 {
			return result, errors.New("阿里云 OSS 双向同步要求关闭官方云同步且使用完整附件模式")
		}
		if err = checkDataImportRecovery(); err != nil {
			return result, err
		}
	}

	var ignore []string
	if !opts.SkipLiveRefresh && wsDir == util.WorkspaceDir {
		ignore, err = loadSyncIgnoreLines()
		if err != nil {
			return result, err
		}
	}
	// 不在双端间自动分发可执行插件、挂件、主题、图标与代码片段。
	ignore = append(ignore, "/plugins/**", "/widgets/**", "/themes/**", "/icons/**", "/storage/petal/**", "/storage/snippets/**")

	root := ossVaultRoot(wsDir, opts.RepoID)
	if err = verifyOSSSyncBinding(root, opts.RepoID, opts.MasterKey); err != nil {
		return result, err
	}
	// 首次同步中断或遇到账本冲突时，也要保留绑定对应的目录。
	if _, statErr := os.Stat(filepath.Join(root, "state.json")); errors.Is(statErr, os.ErrNotExist) {
		if err = writeOSSSyncLocalState(root, OSSSyncLocalState{RepoID: opts.RepoID}); err != nil {
			return result, err
		}
	}
	repoPath := filepath.Join(root, "repo")
	for _, dir := range []string{dataDir, historyDir, tempDir, repoPath} {
		if err = os.MkdirAll(dir, 0755); err != nil {
			return result, err
		}
	}

	devID, devName, devOS := strings.TrimSpace(opts.DeviceID), strings.TrimSpace(opts.DeviceName), strings.TrimSpace(opts.DeviceOS)
	if devID == "" || devName == "" || devOS == "" {
		dID, dName, dOS := currentBackupDeviceInfo()
		if devID == "" {
			devID = dID
		}
		if devName == "" {
			devName = dName
		}
		if devOS == "" {
			devOS = dOS
		}
	}

	localSt := readOSSSyncLocalState(wsDir, opts.RepoID)
	initSeq, initIdx := 0, ""
	if localSt != nil && localSt.RepoID == opts.RepoID {
		initSeq = localSt.HeadSeq
		initIdx = localSt.HeadIndexID
	}

	cloudBackend, err := backuprepo.NewOSSSyncCloud(backuprepo.OSSSyncCloudOptions{
		Store:          opts.Store,
		RepoID:         opts.RepoID,
		RepoPath:       repoPath,
		DeviceID:       devID,
		MasterKey:      opts.MasterKey,
		ConcurrentReqs: 6,
		InitialHeadSeq: initSeq,
		InitialIndexID: initIdx,
	})
	if err != nil {
		return result, err
	}
	if ctx != nil {
		cloudBackend.SetContext(ctx)
	}

	repo, err := dejavu.NewRepoWithOptions(dejavu.Options{
		DataPath:                       dataDir,
		RepoPath:                       repoPath,
		HistoryPath:                    historyDir,
		TempPath:                       tempDir,
		DeviceID:                       devID,
		DeviceName:                     devName,
		DeviceOS:                       devOS,
		AESKey:                         opts.MasterKey,
		Cloud:                          cloudBackend,
		IgnoreLines:                    ignore,
		IgnoreRulePath:                 syncIgnoreRulePath,
		HiddenDirectoryNames:           []string{".siyuan"},
		PreferCanonicalPathsOnDownload: true,
		PathFilter:                     func(info os.FileInfo, abs string) (bool, error) { return syncPathFilter(dataDir, info, abs) },
	})
	if err != nil {
		return result, err
	}
	if !opts.SkipLiveRefresh {
		repo.SetCheckoutHooks(documentAddressingCheckoutHooks(repo))
	}
	if err = repo.ConfigureAssetDownloads(false, filepath.Join(root, "asset-state"), "oss-sync"); err != nil {
		return result, err
	}
	if !opts.SkipLiveRefresh && Conf != nil {
		FlushTxQueue()
		if err = processAssetDownloadRecovery(repo, true); err != nil {
			return result, err
		}
	}

	noPushCtx := map[string]interface{}{
		eventbus.CtxPushMsg: eventbus.CtxPushMsgToNone,
	}

	var (
		changes  *dejavu.MergeResult
		stat     *dejavu.TrafficStat
		plan     ledgermerge.LedgerPlan
		current  *entity.Index
		retries  int
		start    = time.Now()
	)
	for attempt := 0; attempt <= ossSyncMaxRetries; attempt++ {
		if ctx != nil && ctx.Err() != nil {
			return result, ctx.Err()
		}
		current, err = repo.Index("[Sync] OSS", true, noPushCtx)
		if errors.Is(err, dejavu.ErrEmptyIndex) {
			// 全新空白工作空间首次同步：直接从云端拉取最新快照并初始化本地基线。
			cloudLatest, cErr := repo.GetCloudLatest(noPushCtx)
			if cErr != nil {
				return result, cErr
			}
			if cloudLatest == nil || cloudLatest.ID == "" {
				return result, nil
			}
			dlFiles, dlChunks, dlBytes, cErr := repo.DownloadIndex(cloudLatest.ID, noPushCtx)
			if cErr != nil {
				return result, cErr
			}
			upserts, _, cErr := repo.Checkout(cloudLatest.ID, noPushCtx)
			if cErr != nil {
				return result, cErr
			}
			if cErr = repo.UpdateLatest(cloudLatest); cErr != nil {
				return result, cErr
			}
			if cErr = gulu.File.WriteFileSafer(filepath.Join(repoPath, "refs", "latest-sync"), []byte(cloudLatest.ID), 0644); cErr != nil {
				return result, cErr
			}
			headSeq, headIdx := cloudBackend.CurrentHead()
			_ = writeOSSSyncLocalState(root, OSSSyncLocalState{
				RepoID:      opts.RepoID,
				HeadSeq:     headSeq,
				HeadIndexID: headIdx,
				LastSyncAt:  time.Now().UnixMilli(),
			})
			dlStat := &dejavu.TrafficStat{}
			dlStat.DownloadBytes = dlBytes
			dlStat.DownloadFileCount = dlFiles
			dlStat.DownloadChunkCount = dlChunks
			result = OSSSyncResult{
				Upserts:        len(upserts),
				Downloaded:     dlBytes,
				DownloadChunks: dlChunks,
				HeadSeq:        headSeq,
				HeadIndexID:    headIdx,
			}
			if !opts.SkipLiveRefresh && Conf != nil {
				processSyncMergeResult(false, true, &dejavu.MergeResult{Upserts: upserts}, dlStat, "oss-sync", time.Since(start), true, nil)
			}
			return result, nil
		}
		if err != nil {
			return result, err
		}
		plan, err = ledgermerge.PrepareLedgers(repo, current, dataDir, ossSyncRootDir(wsDir), opts.Decisions)
		if err != nil {
			return result, err
		}
		if len(plan.Blocked) > 0 {
			result.LedgerPlan = plan
			headSeq, headIdx := cloudBackend.CurrentHead()
			result.HeadSeq = headSeq
			result.HeadIndexID = headIdx
			return result, nil
		}
		if len(plan.Merged) > 0 {
			current, err = repo.Index("[Sync] OSS Merge database rows", true, noPushCtx)
			if err != nil {
				return result, err
			}
		}
		changes, stat, err = repo.Sync(noPushCtx)
		if err == nil {
			break
		}
		if (errors.Is(err, dejavu.ErrCloudSyncChanged) || errors.Is(err, cloud.ErrCloudObjectChanged) || errors.Is(err, dejavu.ErrCloudLocked)) && attempt < ossSyncMaxRetries {
			retries++
			logging.LogWarnf("OSS sync concurrent commit conflict (attempt %d/%d), retrying merge: %s", attempt+1, ossSyncMaxRetries, err)
			time.Sleep(time.Duration(attempt+1) * 200 * time.Millisecond)
			continue
		}
		return result, err
	}

	if len(plan.Merged) > 0 {
		err = repo.GetFilesIter(current, func(f *entity.File) error {
			if !slices.Contains(plan.Merged, f.Path) {
				return nil
			}
			if slices.ContainsFunc(changes.Upserts, func(up *entity.File) bool { return up.Path == f.Path }) {
				return errors.New("unexpected remote database replacement; inspect oss-sync-repo/recovery")
			}
			changes.Upserts = append(changes.Upserts, f)
			changes.ConflictDetails = slices.DeleteFunc(changes.ConflictDetails, func(c *dejavu.ConflictDetail) bool { return c.Path == f.Path })
			changes.Conflicts = slices.DeleteFunc(changes.Conflicts, func(c *entity.File) bool { return c.Path == f.Path })
			return nil
		})
		if err != nil {
			return result, err
		}
	}

	headSeq, headIdx := cloudBackend.CurrentHead()
	_ = writeOSSSyncLocalState(root, OSSSyncLocalState{
		RepoID:      opts.RepoID,
		HeadSeq:     headSeq,
		HeadIndexID: headIdx,
		LastSyncAt:  time.Now().UnixMilli(),
	})

	result = OSSSyncResult{
		LedgerPlan:     plan,
		Upserts:        len(changes.Upserts),
		Removes:        len(changes.Removes),
		Conflicts:      changes.ConflictPaths(),
		Uploaded:       stat.UploadBytes,
		Downloaded:     stat.DownloadBytes,
		UploadChunks:   stat.UploadChunkCount,
		DownloadChunks: stat.DownloadChunkCount,
		HeadSeq:        headSeq,
		HeadIndexID:    headIdx,
		RetryCount:     retries,
	}

	if !opts.SkipLiveRefresh && Conf != nil {
		processSyncMergeResult(false, true, changes, stat, "oss-sync", time.Since(start), true, nil)
	}
	if id, _, ackErr := repo.AssetDownloadChanges(); ackErr == nil && id != "" {
		if err = repo.AcknowledgeAssetDownloadChanges(id); err != nil {
			return result, err
		}
	}
	return result, nil
}

// ReadOSSSyncRecovery 读取 OSS 同步账本冲突时的 base/local/remote 三份备份供界面逐字段对比。
func ReadOSSSyncRecovery(workspaceDir, ticket string) string {
	if len(ticket) != 64 {
		return `{"Error":"invalid OSS sync conflict ticket"}`
	}
	if _, err := hex.DecodeString(ticket); err != nil {
		return `{"Error":"invalid OSS sync conflict ticket"}`
	}
	if strings.TrimSpace(workspaceDir) == "" {
		workspaceDir = util.WorkspaceDir
	}
	root := filepath.Join(ossSyncRootDir(workspaceDir), "recovery", ticket)
	out := map[string]any{}
	for _, name := range []string{"base", "local", "remote"} {
		raw, err := os.ReadFile(filepath.Join(root, name+".json"))
		if err != nil {
			return `{"Error":"read OSS sync conflict backup failed"}`
		}
		var doc any
		if err = json.Unmarshal(raw, &doc); err != nil {
			return `{"Error":"decode OSS sync conflict backup failed"}`
		}
		out[name] = doc
	}
	data, err := json.Marshal(out)
	if err != nil {
		return `{"Error":"encode OSS sync conflict backup failed"}`
	}
	return string(data)
}
