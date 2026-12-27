// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/siyuan-note/logging"
	"github.com/siyuan-note/siyuan/kernel/backuprepo"
	"github.com/siyuan-note/siyuan/kernel/util"
)

// CloudBackupConfigInput 接收桌面设置页提交的 OSS 配置与仓库初始化/解锁参数。
type CloudBackupConfigInput struct {
	Region          string `json:"region"`
	Endpoint        string `json:"endpoint"`
	Bucket          string `json:"bucket"`
	AccessKeyID     string `json:"accessKeyId"`
	AccessKeySecret string `json:"accessKeySecret"`
	KeyPrefix       string `json:"keyPrefix"`
	RepoID          string `json:"repoID"`
	Passphrase      string `json:"passphrase"`
	RecoveryKey     string `json:"recoveryKey"`
}

// CloudBackupRunSummary 记录最近一次手动或续传备份的结果与请求字节统计。
type CloudBackupRunSummary struct {
	RetentionMessage   string                `json:"retentionMessage,omitempty"`
	Skipped            bool                  `json:"skipped"`
	ResumedPending     bool                  `json:"resumedPending"`
	SnapshotID         string                `json:"snapshotID,omitempty"`
	IndexID            string                `json:"indexID,omitempty"`
	FileCount          int                   `json:"fileCount"`
	TotalSize          int64                 `json:"totalSize"`
	UniqueChunkCount   int                   `json:"uniqueChunkCount"`
	UploadedFiles      int                   `json:"uploadedFiles"`
	UploadedChunks     int                   `json:"uploadedChunks"`
	DeduplicatedFiles  int                   `json:"deduplicatedFiles"`
	DeduplicatedChunks int                   `json:"deduplicatedChunks"`
	UploadedBytes      int64                 `json:"uploadedBytes"`
	FinishedAt         int64                 `json:"finishedAt"`
	RequestStats       backuprepo.StoreStats `json:"requestStats"`
}

// CloudBackupRestoreInput 接收桌面端发起隔离完整恢复的参数。
type CloudBackupRestoreInput struct {
	DeviceID    string `json:"deviceID"`
	SnapshotID  string `json:"snapshotID"`
	TargetDir   string `json:"targetDir"`
	Passphrase  string `json:"passphrase"`
	RecoveryKey string `json:"recoveryKey"`
}

// CloudBackupSnapshotsResponse 返回云端备份历史列表。
type CloudBackupSnapshotsResponse struct {
	OK              bool                           `json:"ok"`
	CurrentDeviceID string                         `json:"currentDeviceID,omitempty"`
	Snapshots       []*backuprepo.SnapshotManifest `json:"snapshots"`
	Error           string                         `json:"error,omitempty"`
}

// CloudBackupStatus 是返回给桌面设置页的安全状态视图，绝不包含任何明文密钥或密码。
type CloudBackupStatus struct {
	RepoIDs                 []string                       `json:"repoIDs,omitempty"`
	OK                      bool                           `json:"ok"`
	Supported               bool                           `json:"supported"`
	Configured              bool                           `json:"configured"`
	VaultUnlocked           bool                           `json:"vaultUnlocked"`
	CurrentDeviceID         string                         `json:"currentDeviceID,omitempty"`
	Config                  backuprepo.DesktopPublicConfig `json:"config"`
	Running                 bool                           `json:"running"`
	Progress                backuprepo.BackupProgress      `json:"progress"`
	HasPending              bool                           `json:"hasPending"`
	PendingSnapshotID       string                         `json:"pendingSnapshotID,omitempty"`
	PendingIndexID          string                         `json:"pendingIndexID,omitempty"`
	LastPublishedAt         int64                          `json:"lastPublishedAt,omitempty"`
	LastCheckedAt           int64                          `json:"lastCheckedAt,omitempty"`
	LastPublishedSnapshotID string                         `json:"lastPublishedSnapshotID,omitempty"`
	LastPublishedIndexID    string                         `json:"lastPublishedIndexID,omitempty"`
	LastAttemptAt           int64                          `json:"lastAttemptAt,omitempty"`
	LastError               string                         `json:"lastError,omitempty"`
	LastResult              *CloudBackupRunSummary         `json:"lastResult,omitempty"`
	RestoreRunning          bool                           `json:"restoreRunning"`
	RestoreProgress         backuprepo.RestoreProgress     `json:"restoreProgress"`
	LastRestoreAt           int64                          `json:"lastRestoreAt,omitempty"`
	LastRestoreError        string                         `json:"lastRestoreError,omitempty"`
	LastRestoreResult       *backuprepo.RestoreResult      `json:"lastRestoreResult,omitempty"`
	LANIsolated             bool                           `json:"lanIsolated"`
	LANIsolation            *backuprepo.LANIsolationState  `json:"lanIsolation,omitempty"`
	CreatedNewVault         bool                           `json:"createdNewVault,omitempty"`
	Message                 string                         `json:"message,omitempty"`
	Error                   string                         `json:"error,omitempty"`
}

type cloudBackupStatsProvider interface {
	Stats() backuprepo.StoreStats
	ResetStats()
}

type cloudBackupConnChecker interface {
	CheckConnection(ctx context.Context, prefix string) error
}

var (
	cloudBackupMu       sync.Mutex
	cloudBackupRunning  bool
	cloudBackupProg     backuprepo.BackupProgress
	cloudBackupLastAt   int64
	cloudBackupLastErr  string
	cloudBackupLastRes  *CloudBackupRunSummary
	cloudRestoreRunning bool
	cloudRestoreProg    backuprepo.RestoreProgress
	cloudRestoreLastAt  int64
	cloudRestoreLastErr string
	cloudRestoreLastRes *backuprepo.RestoreResult

	// 测试可替换后端工厂、KDF 参数与磁盘空间探测函数；生产环境默认使用真实实现。
	cloudBackupStoreFactory = func(cfg backuprepo.OSSConfig) (backuprepo.ObjectStore, error) {
		return backuprepo.NewOSSStore(cfg)
	}
	cloudBackupKDFParams   = backuprepo.DefaultKDFParams
	cloudBackupDiskSpaceFn func(dir string) (uint64, error)
)

func desktopCloudBackupConfigDir() (string, error) {
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cacheDir, "YouthLite", "CloudBackup"), nil
}

func cloudBackupJSON(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return `{"ok":false,"error":"encode cloud backup result failed"}`
	}
	return string(data)
}

func buildOSSConfigFromDesktop(cfg *backuprepo.DesktopConfig) backuprepo.OSSConfig {
	return backuprepo.OSSConfig{
		Region:           cfg.Region,
		Endpoint:         cfg.Endpoint,
		Bucket:           cfg.Bucket,
		AccessKeyID:      cfg.Secrets.AccessKeyID,
		AccessKeySecret:  cfg.Secrets.AccessKeySecret,
		KeyPrefix:        cfg.KeyPrefix,
		RetryMaxAttempts: 3,
		ConnectTimeout:   10 * time.Second,
		ReadWriteTimeout: 30 * time.Second,
	}
}

func mergeDesktopCloudConfig(existing *backuprepo.DesktopConfig, req CloudBackupConfigInput) backuprepo.DesktopConfig {
	var out backuprepo.DesktopConfig
	if existing != nil {
		out = *existing
	}
	if v := strings.TrimSpace(req.Region); v != "" {
		out.Region = v
	}
	if v := strings.TrimSpace(req.Endpoint); v != "" {
		out.Endpoint = v
	}
	if v := strings.TrimSpace(req.Bucket); v != "" {
		out.Bucket = v
	}
	// KeyPrefix 允许显式清空（改回正式前缀）或修改；若传入非空字符串则规范化。
	out.KeyPrefix = strings.Trim(strings.TrimSpace(req.KeyPrefix), "/")
	if v := strings.TrimSpace(req.RepoID); v != "" {
		out.RepoID = v
	}
	if v := strings.TrimSpace(req.AccessKeyID); v != "" {
		out.Secrets.AccessKeyID = v
	}
	if v := strings.TrimSpace(req.AccessKeySecret); v != "" {
		out.Secrets.AccessKeySecret = v
	}
	out.AccessKeyIDHint = backuprepo.MaskAccessKeyID(out.Secrets.AccessKeyID)
	out.HasCredentials = out.Secrets.AccessKeyID != "" && out.Secrets.AccessKeySecret != ""
	return out
}

func readLocalWorkspaceBackupState(repoID string) *backuprepo.LocalBackupState {
	if util.WorkspaceDir == "" {
		return nil
	}
	statePath := filepath.Join(backuprepo.LocalVaultDir(filepath.Join(util.WorkspaceDir, "backup-repo"), "state/state.json", repoID), "state", "state.json")
	raw, err := os.ReadFile(statePath)
	if err != nil {
		return nil
	}
	var st backuprepo.LocalBackupState
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil
	}
	if repoID != "" && st.RepoID != "" && st.RepoID != repoID {
		return nil
	}
	return &st
}

func buildCloudBackupStatusLocked() CloudBackupStatus {
	curDevID, _, _ := currentBackupDeviceInfo()
	isoState, _ := backuprepo.ReadLANIsolation(util.WorkspaceDir)
	st := CloudBackupStatus{
		OK:               true,
		Supported:        backuprepo.LocalSecretProtectionSupported(),
		CurrentDeviceID:  curDevID,
		Running:          cloudBackupRunning,
		Progress:         cloudBackupProg,
		LastAttemptAt:    cloudBackupLastAt,
		LastError:        cloudBackupLastErr,
		RestoreRunning:   cloudRestoreRunning,
		RestoreProgress:  cloudRestoreProg,
		LastRestoreAt:    cloudRestoreLastAt,
		LastRestoreError: cloudRestoreLastErr,
		LANIsolated:      backuprepo.IsLANIsolated(util.WorkspaceDir),
		LANIsolation:     isoState,
	}
	if cloudBackupLastRes != nil {
		cp := *cloudBackupLastRes
		st.LastResult = &cp
	}
	if cloudRestoreLastRes != nil {
		cp := *cloudRestoreLastRes
		st.LastRestoreResult = &cp
	}
	cfgDir, err := desktopCloudBackupConfigDir()
	if err != nil {
		st.OK = false
		st.Error = "无法定位本机云端备份配置目录"
		return st
	}
	cfg, err := backuprepo.LoadDesktopConfig(cfgDir)
	if err != nil {
		st.OK = false
		st.Error = "读取本机加密凭据失败：" + err.Error()
		return st
	}
	if cfg != nil {
		st.Config = cfg.DesktopPublicConfig
		st.Configured = cfg.Region != "" && cfg.Bucket != "" && cfg.HasCredentials
		st.VaultUnlocked = st.Configured && cfg.VaultUnlocked
	}
	if localSt := readLocalWorkspaceBackupState(st.Config.RepoID); localSt != nil {
		st.LastPublishedAt = localSt.LastPublishedAt
		st.LastCheckedAt = max(localSt.LastCheckedAt, localSt.LastPublishedAt)
		st.LastPublishedIndexID = localSt.LastPublishedIndexID
		st.LastPublishedSnapshotID = localSt.LastPublishedSnapshotID
		if localSt.Pending != nil {
			st.HasPending = true
			st.PendingSnapshotID = localSt.Pending.SnapshotID
			st.PendingIndexID = localSt.Pending.IndexID
		}
	}
	return st
}

// CloudBackupStatusDesktop 返回当前桌面端云端加密备份的配置、运行进度与待续传状态。
func CloudBackupStatusDesktop() string {
	cloudBackupMu.Lock()
	defer cloudBackupMu.Unlock()
	return cloudBackupJSON(buildCloudBackupStatusLocked())
}

// CloudBackupTestConnectionDesktop 测试 OSS 连接与 RAM 前缀列举权限，不写入也不删除对象。
func CloudBackupTestConnectionDesktop(req CloudBackupConfigInput) string {
	if !backuprepo.LocalSecretProtectionSupported() {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "当前系统暂不支持 Windows DPAPI 凭据保护"})
	}
	cfgDir, err := desktopCloudBackupConfigDir()
	if err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "无法定位本机配置目录"})
	}
	existing, _ := backuprepo.LoadDesktopConfig(cfgDir)
	merged := mergeDesktopCloudConfig(existing, req)
	store, err := cloudBackupStoreFactory(buildOSSConfigFromDesktop(&merged))
	if err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: err.Error()})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return cloudBackupJSON(discoverCloudVaults(ctx, store))
}

// CloudBackupConfigureDesktop 使用 DPAPI 保存 OSS 配置，并初始化全新云端加密仓库或解锁已有云端仓库。
func CloudBackupConfigureDesktop(req CloudBackupConfigInput) string {
	if !backuprepo.LocalSecretProtectionSupported() {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "当前系统暂不支持 Windows DPAPI 凭据保护"})
	}
	cloudBackupMu.Lock()
	if cloudBackupRunning || cloudRestoreRunning {
		cloudBackupMu.Unlock()
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "当前正在执行云端备份或恢复任务，请等待完成后再修改配置"})
	}
	cloudBackupMu.Unlock()

	cfgDir, err := desktopCloudBackupConfigDir()
	if err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "无法定位本机配置目录"})
	}
	existing, _ := backuprepo.LoadDesktopConfig(cfgDir)
	merged := mergeDesktopCloudConfig(existing, req)
	if merged.Region == "" || merged.Bucket == "" || !merged.HasCredentials {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "请完整填写 Region、Bucket 及 AccessKey 凭据"})
	}
	store, err := cloudBackupStoreFactory(buildOSSConfigFromDesktop(&merged))
	if err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: err.Error()})
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if checker, ok := store.(cloudBackupConnChecker); ok {
		if err := checker.CheckConnection(ctx, ""); err != nil {
			return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "OSS 连接校验失败：" + err.Error()})
		}
	}

	passphrase := req.Passphrase
	recoveryKey := strings.TrimSpace(req.RecoveryKey)
	createdNewVault := false

	previous := ""
	if existing != nil {
		previous = existing.RepoID
	}
	id := strings.TrimSpace(req.RepoID)
	sameVault := existing != nil && id != "" && id == previous && existing.Bucket == merged.Bucket && existing.KeyPrefix == merged.KeyPrefix
	if !sameVault || !merged.VaultUnlocked || passphrase != "" || recoveryKey != "" {
		resolved, mk, result := openCloudVault(ctx, store, id, previous, passphrase, recoveryKey)
		if !result.OK {
			return cloudBackupJSON(result)
		}
		merged.RepoID = resolved
		createdNewVault = result.CreatedNewVault
		if err = merged.SetMasterKey(mk); err != nil {
			return cloudBackupJSON(CloudBackupStatus{Error: err.Error()})
		}
	}
	if err = backuprepo.SaveDesktopConfig(cfgDir, merged); err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "保存本机 DPAPI 加密配置失败：" + err.Error()})
	}

	cloudBackupMu.Lock()
	cloudBackupLastErr = ""
	st := buildCloudBackupStatusLocked()
	st.CreatedNewVault = createdNewVault
	if createdNewVault {
		st.Message = "已创建并解锁云端加密仓库，请立即点击「导出离线恢复密钥」妥善备份。"
	} else {
		st.Message = "云端加密仓库配置已保存并解锁。"
	}
	cloudBackupMu.Unlock()
	return cloudBackupJSON(st)
}

// CloudBackupStartDesktop 异步启动一次手动增量备份（或续传上次未发布快照）。
func CloudBackupStartDesktop(memo string, fullCheck, force bool) string {
	if !backuprepo.LocalSecretProtectionSupported() {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "当前系统暂不支持 Windows DPAPI 凭据保护"})
	}
	if util.WorkspaceDir == "" {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "工作空间未初始化"})
	}
	cfgDir, err := desktopCloudBackupConfigDir()
	if err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "无法定位本机配置目录"})
	}
	cfg, err := backuprepo.LoadDesktopConfig(cfgDir)
	if err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "读取云端备份配置失败：" + err.Error()})
	}
	if cfg == nil || !cfg.HasCredentials || !cfg.VaultUnlocked {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "请先完成阿里云 OSS 配置并解锁云端备份仓库"})
	}
	masterKey, err := cfg.MasterKeyBytes()
	if err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "云端备份主密钥不可用，请重新输入恢复密码解锁"})
	}
	store, err := cloudBackupStoreFactory(buildOSSConfigFromDesktop(cfg))
	if err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: err.Error()})
	}

	deviceID, deviceName, deviceOS := currentBackupDeviceInfo()
	engine, err := backuprepo.NewEngine(backuprepo.EngineOptions{
		WorkspaceDir: util.WorkspaceDir,
		RepoID:       cfg.RepoID,
		DeviceID:     deviceID,
		DeviceName:   deviceName,
		DeviceOS:     deviceOS,
		MasterKey:    masterKey,
		Store:        store,
	})
	if err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: err.Error()})
	}

	cloudBackupMu.Lock()
	if cloudRestoreRunning {
		cloudBackupMu.Unlock()
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "当前正在执行云端恢复任务，请等待完成后再发起备份"})
	}
	if cloudBackupRunning {
		st := buildCloudBackupStatusLocked()
		st.Message = "备份任务已在运行中。"
		cloudBackupMu.Unlock()
		return cloudBackupJSON(st)
	}
	cloudBackupRunning = true
	cloudBackupLastAt = time.Now().UnixMilli()
	cloudBackupLastErr = ""
	cloudBackupProg = backuprepo.BackupProgress{
		Phase:   "preparing",
		Message: "正在落盘编辑事务并生成本地一致性快照……",
	}
	st := buildCloudBackupStatusLocked()
	st.Message = "已启动云端增量备份任务。"
	cloudBackupMu.Unlock()

	go runDesktopCloudBackupAsync(engine, store, memo, fullCheck, force, true)
	return cloudBackupJSON(st)
}

func currentBackupDeviceInfo() (id, name, osName string) {
	id, name, osName = "windows-desktop", "Windows", "windows"
	if Conf != nil {
		if sys := Conf.System.Load(); sys != nil {
			if backuprepo.IsValidSafeID(sys.ID) {
				id = sys.ID
			}
			if sys.Name != "" {
				name = sys.Name
			}
			if sys.OS != "" {
				osName = sys.OS
			}
		}
	}
	return id, name, osName
}

func runDesktopCloudBackupAsync(engine *backuprepo.Engine, store backuprepo.ObjectStore, memo string, fullCheck, force, autoRetention bool) {
	defer logging.Recover()
	defer func() {
		cloudBackupMu.Lock()
		cloudBackupRunning = false
		cloudBackupMu.Unlock()
	}()

	if sp, ok := store.(cloudBackupStatsProvider); ok {
		sp.ResetStats()
	}

	ctx := context.Background()
	opts := backuprepo.BackupOptions{
		Memo:      memo,
		FullCheck: fullCheck,
		Force:     force,
		OnProgress: func(p backuprepo.BackupProgress) {
			cloudBackupMu.Lock()
			cloudBackupProg = p
			cloudBackupMu.Unlock()
		},
	}

	// 第一阶段：在模型层同步锁内 FlushTxQueue 并创建固定本地快照，完成后立即释放同步锁，不阻塞双向同步。
	var (
		pending *backuprepo.PendingSnapshot
		skipped bool
		resumed bool
		err     error
	)
	func() {
		lockSync()
		defer unlockSync()
		FlushTxQueue()
		pending, skipped, resumed, err = engine.PrepareSnapshot(ctx, opts)
	}()

	if err != nil {
		finishDesktopCloudBackupFailure(err)
		return
	}
	if skipped {
		localSt, _ := engine.LoadState()
		var reqStats backuprepo.StoreStats
		if sp, ok := store.(cloudBackupStatsProvider); ok {
			reqStats = sp.Stats()
		}
		retentionMessage := ""
		if autoRetention {
			retentionMessage = engine.AutoRetention(ctx)
		}
		summary := &CloudBackupRunSummary{
			RetentionMessage: retentionMessage,
			Skipped:          true,
			SnapshotID:   localSt.LastPublishedSnapshotID,
			IndexID:      localSt.LastPublishedIndexID,
			FinishedAt:   time.Now().UnixMilli(),
			RequestStats: reqStats,
		}
		cloudBackupMu.Lock()
		cloudBackupProg = backuprepo.BackupProgress{Phase: "skipped", Message: "自上次备份以来无新增或修改内容，已跳过上传。"}
		cloudBackupLastRes = summary
		cloudBackupLastErr = ""
		cloudBackupMu.Unlock()
		return
	}

	// 第二阶段：不持有同步锁执行去重校验、增量上传和原子发布。
	res, err := engine.UploadSnapshot(ctx, pending, opts)
	if err != nil {
		finishDesktopCloudBackupFailure(err)
		return
	}
	res.ResumedPending = resumed
	retentionMessage := ""
	if autoRetention {
		retentionMessage = engine.AutoRetention(ctx)
	}

	var reqStats backuprepo.StoreStats
	if sp, ok := store.(cloudBackupStatsProvider); ok {
		reqStats = sp.Stats()
	}
	summary := &CloudBackupRunSummary{
		RetentionMessage:   retentionMessage,
		Skipped:            false,
		ResumedPending:     resumed,
		SnapshotID:         res.SnapshotID,
		IndexID:            res.IndexID,
		FileCount:          res.FileCount,
		TotalSize:          res.TotalSize,
		UniqueChunkCount:   res.UniqueChunkCount,
		UploadedFiles:      res.UploadedFiles,
		UploadedChunks:     res.UploadedChunks,
		DeduplicatedFiles:  res.DeduplicatedFiles,
		DeduplicatedChunks: res.DeduplicatedChunks,
		UploadedBytes:      res.UploadedBytes,
		FinishedAt:         time.Now().UnixMilli(),
		RequestStats:       reqStats,
	}
	cloudBackupMu.Lock()
	cloudBackupProg = backuprepo.BackupProgress{
		Phase:              "completed",
		Done:               res.UploadedChunks + res.UploadedFiles + res.DeduplicatedChunks + res.DeduplicatedFiles,
		Total:              res.UploadedChunks + res.UploadedFiles + res.DeduplicatedChunks + res.DeduplicatedFiles,
		UploadedFiles:      res.UploadedFiles,
		UploadedChunks:     res.UploadedChunks,
		DeduplicatedFiles:  res.DeduplicatedFiles,
		DeduplicatedChunks: res.DeduplicatedChunks,
		UploadedBytes:      res.UploadedBytes,
		Message:            "云端加密增量备份完成。",
	}
	cloudBackupLastRes = summary
	cloudBackupLastErr = ""
	cloudBackupMu.Unlock()
}

func finishDesktopCloudBackupFailure(err error) {
	logging.LogErrorf("desktop cloud backup failed: %s", err)
	cloudBackupMu.Lock()
	cloudBackupLastErr = err.Error()
	cloudBackupProg = backuprepo.BackupProgress{
		Phase:   "failed",
		Message: "备份失败：" + err.Error(),
	}
	cloudBackupMu.Unlock()
}

// CloudBackupExportRecoveryKeyDesktop 将本机受 DPAPI 保护的离线恢复密钥直接写入用户选定的目标路径。
// 不通过 HTTP 响应返回主密钥内容，禁止写入工作空间 data/ 目录，且不覆盖已有同名文件。
func CloudBackupExportRecoveryKeyDesktop(targetPath string) string {
	if !backuprepo.LocalSecretProtectionSupported() {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "当前系统暂不支持 Windows DPAPI 凭据保护"})
	}
	targetPath = strings.TrimSpace(targetPath)
	if targetPath == "" || !filepath.IsAbs(targetPath) {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "请提供有效的绝对保存路径"})
	}
	absTarget, err := filepath.Abs(targetPath)
	if err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "无法解析保存路径"})
	}
	if util.DataDir != "" {
		if absData, dErr := filepath.Abs(util.DataDir); dErr == nil {
			if rel, rErr := filepath.Rel(absData, absTarget); rErr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
				return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "离线恢复密钥不能保存在笔记 data 目录内，请另选安全位置"})
			}
		}
	}
	cfgDir, err := desktopCloudBackupConfigDir()
	if err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "无法定位本机配置目录"})
	}
	cfg, err := backuprepo.LoadDesktopConfig(cfgDir)
	if err != nil || cfg == nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "尚未配置或解锁云端备份仓库"})
	}
	recoveryKey, err := cfg.ExportOfflineRecoveryKey()
	if err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: err.Error()})
	}
	f, err := os.OpenFile(absTarget, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "目标文件已存在，请换一个文件名"})
		}
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "写入离线恢复密钥失败：" + err.Error()})
	}
	_, writeErr := f.WriteString(recoveryKey + "\n")
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(absTarget)
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "保存离线恢复密钥失败"})
	}
	return cloudBackupJSON(CloudBackupStatus{
		OK:      true,
		Message: fmt.Sprintf("离线恢复密钥已导出至 %s，请妥善离线保存，切勿放入笔记。", filepath.Base(absTarget)),
	})
}

func manageCloudRetention(store backuprepo.ObjectStore, repo string, key []byte, payload string) string {
	var req backuprepo.RetentionRequest
	if json.Unmarshal([]byte(payload), &req) != nil || req.Action == "auto" {
		return cloudBackupJSON(CloudBackupSnapshotsResponse{Error: "无效的管理请求"})
	}
	if req.Action == "save" || req.Action == "delete" {
		if iso, err := backuprepo.ReadLANIsolation(util.WorkspaceDir); err != nil || iso != nil {
			return cloudBackupJSON(CloudBackupSnapshotsResponse{Error: "恢复隔离期间无法修改保留规则或删除备份"})
		}
	}
	r, err := backuprepo.ManageRetention(context.Background(), store, repo, key, req)
	if err != nil {
		return cloudBackupJSON(CloudBackupSnapshotsResponse{Error: err.Error()})
	}
	return cloudBackupJSON(map[string]any{"ok": true, "report": r})
}

// CloudBackupListSnapshotsDesktop 从云端列举并解密全部设备的历史快照清单，支持按设备或系统筛选。
func CloudBackupListSnapshotsDesktop(deviceFilter string) string {
	return cloudHistoryDesktop(deviceFilter, "")
}

func CloudRetentionDesktop(payload string) string {
	return cloudHistoryDesktop("", payload)
}

func cloudHistoryDesktop(deviceFilter, payload string) string {
	if !backuprepo.LocalSecretProtectionSupported() {
		return cloudBackupJSON(CloudBackupSnapshotsResponse{OK: false, Error: "当前系统暂不支持 Windows DPAPI 凭据保护"})
	}
	cfgDir, err := desktopCloudBackupConfigDir()
	if err != nil {
		return cloudBackupJSON(CloudBackupSnapshotsResponse{OK: false, Error: "无法定位本机配置目录"})
	}
	cfg, err := backuprepo.LoadDesktopConfig(cfgDir)
	if err != nil {
		return cloudBackupJSON(CloudBackupSnapshotsResponse{OK: false, Error: "读取云端备份配置失败：" + err.Error()})
	}
	if cfg == nil || !cfg.HasCredentials || !cfg.VaultUnlocked {
		return cloudBackupJSON(CloudBackupSnapshotsResponse{OK: false, Error: "请先完成阿里云 OSS 配置并解锁云端备份仓库"})
	}
	masterKey, err := cfg.MasterKeyBytes()
	if err != nil {
		return cloudBackupJSON(CloudBackupSnapshotsResponse{OK: false, Error: "云端备份主密钥不可用，请重新解锁仓库"})
	}
	store, err := cloudBackupStoreFactory(buildOSSConfigFromDesktop(cfg))
	if err != nil {
		return cloudBackupJSON(CloudBackupSnapshotsResponse{OK: false, Error: err.Error()})
	}
	if payload != "" {
		return manageCloudRetention(store, cfg.RepoID, masterKey, payload)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	all, err := backuprepo.ListSnapshots(ctx, store, cfg.RepoID, masterKey)
	if err != nil {
		return cloudBackupJSON(CloudBackupSnapshotsResponse{OK: false, Error: "读取云端备份历史失败：" + err.Error()})
	}
	curDevID, _, _ := currentBackupDeviceInfo()
	filter := strings.TrimSpace(deviceFilter)
	filtered := make([]*backuprepo.SnapshotManifest, 0, len(all))
	for _, snap := range all {
		switch strings.ToLower(filter) {
		case "", "all":
			filtered = append(filtered, snap)
		case "current":
			if snap.DeviceID == curDevID {
				filtered = append(filtered, snap)
			}
		case "windows", "android":
			if strings.EqualFold(snap.DeviceOS, filter) {
				filtered = append(filtered, snap)
			}
		default:
			if snap.DeviceID == filter {
				filtered = append(filtered, snap)
			}
		}
	}
	return cloudBackupJSON(CloudBackupSnapshotsResponse{
		OK:              true,
		CurrentDeviceID: curDevID,
		Snapshots:       filtered,
	})
}

func pathsOverlap(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return false
	}
	relAB, err1 := filepath.Rel(absA, absB)
	if err1 == nil && (relAB == "." || (!strings.HasPrefix(relAB, ".."+string(os.PathSeparator)) && relAB != "..")) {
		return true
	}
	relBA, err2 := filepath.Rel(absB, absA)
	if err2 == nil && (relBA == "." || (!strings.HasPrefix(relBA, ".."+string(os.PathSeparator)) && relBA != "..")) {
		return true
	}
	return false
}

// CloudBackupRestoreStartDesktop 异步启动一次隔离完整恢复到全新空目录，绝不覆盖或触碰当前正式工作空间。
func CloudBackupRestoreStartDesktop(req CloudBackupRestoreInput) string {
	if !backuprepo.LocalSecretProtectionSupported() {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "当前系统暂不支持 Windows DPAPI 凭据保护"})
	}
	deviceID := strings.TrimSpace(req.DeviceID)
	snapshotID := strings.TrimSpace(req.SnapshotID)
	targetDir := strings.TrimSpace(req.TargetDir)
	if !backuprepo.IsValidSafeID(deviceID) || !backuprepo.IsValidSafeID(snapshotID) {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "无效的设备或快照标识"})
	}
	if targetDir == "" || !filepath.IsAbs(targetDir) {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "请选择有效的绝对目标空目录"})
	}
	if pathsOverlap(util.WorkspaceDir, targetDir) {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "为保护当前数据，禁止将历史备份恢复到当前工作空间或其父子目录，请另选独立空目录"})
	}

	cfgDir, err := desktopCloudBackupConfigDir()
	if err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "无法定位本机配置目录"})
	}
	cfg, err := backuprepo.LoadDesktopConfig(cfgDir)
	if err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "读取云端备份配置失败：" + err.Error()})
	}
	if cfg == nil || !cfg.HasCredentials || cfg.RepoID == "" {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "请先配置阿里云 OSS 并解锁云端备份仓库"})
	}
	var masterKey []byte
	if req.Passphrase == "" && strings.TrimSpace(req.RecoveryKey) == "" {
		masterKey, err = cfg.MasterKeyBytes()
		if err != nil {
			return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "当前仓库尚未解锁，请输入恢复密码或离线恢复密钥"})
		}
	}
	store, err := cloudBackupStoreFactory(buildOSSConfigFromDesktop(cfg))
	if err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: err.Error()})
	}

	cloudBackupMu.Lock()
	if cloudBackupRunning {
		cloudBackupMu.Unlock()
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "当前正在执行云端备份任务，请等待完成后再恢复"})
	}
	if cloudRestoreRunning {
		st := buildCloudBackupStatusLocked()
		st.Message = "恢复任务已在运行中。"
		cloudBackupMu.Unlock()
		return cloudBackupJSON(st)
	}
	cloudRestoreRunning = true
	cloudRestoreLastAt = time.Now().UnixMilli()
	cloudRestoreLastErr = ""
	cloudRestoreProg = backuprepo.RestoreProgress{
		Phase:   "preflight",
		Message: "正在预检目标空间、恢复凭据与快照清单……",
	}
	st := buildCloudBackupStatusLocked()
	st.Message = "已启动云端快照隔离恢复任务。"
	cloudBackupMu.Unlock()

	diskFn := cloudBackupDiskSpaceFn
	restoreOpts := backuprepo.RestoreOptions{
		Store:              store,
		RepoID:             cfg.RepoID,
		DeviceID:           deviceID,
		SnapshotID:         snapshotID,
		MasterKey:          masterKey,
		Passphrase:         req.Passphrase,
		RecoveryKey:        strings.TrimSpace(req.RecoveryKey),
		TargetWorkspaceDir: targetDir,
		DiskSpaceFn:        diskFn,
		OnProgress: func(p backuprepo.RestoreProgress) {
			cloudBackupMu.Lock()
			cloudRestoreProg = p
			cloudBackupMu.Unlock()
		},
	}
	go runDesktopCloudRestoreAsync(restoreOpts)
	return cloudBackupJSON(st)
}

func runDesktopCloudRestoreAsync(opts backuprepo.RestoreOptions) {
	defer logging.Recover()
	defer func() {
		cloudBackupMu.Lock()
		cloudRestoreRunning = false
		cloudBackupMu.Unlock()
	}()

	res, err := backuprepo.RestoreWorkspace(context.Background(), opts)
	if err != nil {
		logging.LogErrorf("desktop cloud restore failed: %s", err)
		cloudBackupMu.Lock()
		cloudRestoreLastErr = err.Error()
		cloudRestoreProg = backuprepo.RestoreProgress{
			Phase:   "failed",
			Message: "恢复失败：" + err.Error(),
		}
		cloudBackupMu.Unlock()
		return
	}
	cloudBackupMu.Lock()
	cloudRestoreLastRes = res
	cloudRestoreLastErr = ""
	cloudRestoreProg = backuprepo.RestoreProgress{
		Phase:           "completed",
		Done:            res.RestoredFiles,
		Total:           res.RestoredFiles,
		DownloadedBytes: res.DownloadedBytes,
		Message:         fmt.Sprintf("已隔离恢复 %d 个文件至 %s（已自动禁止双向同步）。", res.RestoredFiles, res.TargetWorkspaceDir),
	}
	cloudBackupMu.Unlock()
}

// CloudBackupClearLANIsolationDesktop 在用户核对恢复副本并明确确认后，解除当前工作空间的同步隔离标记。
func CloudBackupClearLANIsolationDesktop(confirm bool) string {
	if !confirm {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "解除同步隔离必须明确确认"})
	}
	if util.WorkspaceDir == "" {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "工作空间未初始化"})
	}
	if err := backuprepo.ClearLANIsolation(util.WorkspaceDir); err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "解除同步隔离失败：" + err.Error()})
	}
	cloudBackupMu.Lock()
	st := buildCloudBackupStatusLocked()
	st.Message = "已解除当前工作空间的同步隔离，可在阿里云 OSS 同步面板检查设置。"
	cloudBackupMu.Unlock()
	return cloudBackupJSON(st)
}
