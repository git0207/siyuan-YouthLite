// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package model

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/siyuan-note/siyuan/kernel/backuprepo"
	"github.com/siyuan-note/siyuan/kernel/util"
)

// MobileCloudBackupConfig 由 Android 原生层（Keystore 解密后）在单次调用时传入内存，Go 层不落盘保存明文凭据。
type MobileCloudBackupConfig struct {
	Region          string `json:"region"`
	Endpoint        string `json:"endpoint"`
	Bucket          string `json:"bucket"`
	AccessKeyID     string `json:"accessKeyId"`
	AccessKeySecret string `json:"accessKeySecret"`
	KeyPrefix       string `json:"keyPrefix,omitempty"`
	RepoID          string `json:"repoID,omitempty"`
	MasterKeyBase64 string `json:"masterKeyBase64,omitempty"`
	Passphrase      string `json:"passphrase,omitempty"`
	RecoveryKey     string `json:"recoveryKey,omitempty"`
	DeviceID        string `json:"deviceID,omitempty"`
	DeviceName      string `json:"deviceName,omitempty"`
	DeviceOS        string `json:"deviceOS,omitempty"`
	LastLANSyncAt   int64  `json:"lastLANSyncAt,omitempty"`
}

// MobileCloudBackupConfigureResult 仅返回给 Android 原生层，由原生层用 Keystore 加密保存 MasterKeyBase64 并剥离后再返回前端。
type MobileCloudBackupConfigureResult struct {
	OK              bool   `json:"ok"`
	RepoID          string `json:"repoID,omitempty"`
	MasterKeyBase64 string `json:"masterKeyBase64,omitempty"`
	CreatedNewVault bool   `json:"createdNewVault,omitempty"`
	Message         string `json:"message,omitempty"`
	Error           string `json:"error,omitempty"`
}

func mobileOSSConfig(cfg MobileCloudBackupConfig) backuprepo.OSSConfig {
	return backuprepo.OSSConfig{
		Region:           strings.TrimSpace(cfg.Region),
		Endpoint:         strings.TrimSpace(cfg.Endpoint),
		Bucket:           strings.TrimSpace(cfg.Bucket),
		AccessKeyID:      strings.TrimSpace(cfg.AccessKeyID),
		AccessKeySecret:  strings.TrimSpace(cfg.AccessKeySecret),
		KeyPrefix:        strings.Trim(strings.TrimSpace(cfg.KeyPrefix), "/"),
		RetryMaxAttempts: 3,
		ConnectTimeout:   15 * time.Second,
		ReadWriteTimeout: 45 * time.Second,
	}
}

func mobileDeviceInfo(cfg MobileCloudBackupConfig) (id, name, osName string) {
	id, name, osName = currentBackupDeviceInfo()
	if osName == "windows" {
		osName = "android"
	}
	if id == "windows-desktop" {
		id = "android-mobile"
	}
	if name == "Windows" {
		name = "Android"
	}
	if backuprepo.IsValidSafeID(strings.TrimSpace(cfg.DeviceID)) {
		id = strings.TrimSpace(cfg.DeviceID)
	}
	if strings.TrimSpace(cfg.DeviceName) != "" {
		name = strings.TrimSpace(cfg.DeviceName)
	}
	if strings.TrimSpace(cfg.DeviceOS) != "" {
		osName = strings.TrimSpace(cfg.DeviceOS)
	}
	return id, name, osName
}

// CloudBackupStatusMobile 返回移动端云端备份的实时进度、待续传状态与局域网隔离状态。
// publicConfigJSON 由 Android 原生层传入非敏感配置元数据（不含 AK/SK/主密钥）。
func CloudBackupStatusMobile(publicConfigJSON string) string {
	var pub backuprepo.DesktopPublicConfig
	if strings.TrimSpace(publicConfigJSON) != "" {
		_ = json.Unmarshal([]byte(publicConfigJSON), &pub)
	}
	curDevID, _, _ := mobileDeviceInfo(MobileCloudBackupConfig{})
	isoState, _ := backuprepo.ReadLANIsolation(util.WorkspaceDir)

	cloudBackupMu.Lock()
	defer cloudBackupMu.Unlock()

	st := CloudBackupStatus{
		OK:               true,
		Supported:        true,
		Configured:       pub.Region != "" && pub.Bucket != "" && pub.HasCredentials,
		VaultUnlocked:    pub.Region != "" && pub.Bucket != "" && pub.HasCredentials && pub.VaultUnlocked,
		CurrentDeviceID:  curDevID,
		Config:           pub,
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
	if localSt := readLocalWorkspaceBackupState(pub.RepoID); localSt != nil {
		st.LastPublishedAt = localSt.LastPublishedAt
		st.LastPublishedIndexID = localSt.LastPublishedIndexID
		st.LastPublishedSnapshotID = localSt.LastPublishedSnapshotID
		if localSt.Pending != nil {
			st.HasPending = true
			st.PendingSnapshotID = localSt.Pending.SnapshotID
			st.PendingIndexID = localSt.Pending.IndexID
		}
	}
	return cloudBackupJSON(st)
}

// CloudBackupTestMobile 测试移动端 OSS 连接与 RAM 前缀列举权限。
func CloudBackupTestMobile(configJSON string) string {
	var cfg MobileCloudBackupConfig
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "云端备份配置格式无效"})
	}
	store, err := cloudBackupStoreFactory(mobileOSSConfig(cfg))
	if err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: err.Error()})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if checker, ok := store.(cloudBackupConnChecker); ok {
		err = checker.CheckConnection(ctx, "")
	} else {
		_, err = store.List(ctx, "")
	}
	if err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "连接测试失败：" + err.Error()})
	}
	return cloudBackupJSON(CloudBackupStatus{OK: true, Supported: true, Message: "连接成功，OSS 凭据与权限校验通过。"})
}

// CloudBackupConfigureMobile 验证 OSS 连接并初始化或解锁云端加密仓库，返回待 Keystore 加密保存的 RepoID 与主密钥。
func CloudBackupConfigureMobile(configJSON string) string {
	cloudBackupMu.Lock()
	if cloudBackupRunning || cloudRestoreRunning {
		cloudBackupMu.Unlock()
		return cloudBackupJSON(MobileCloudBackupConfigureResult{OK: false, Error: "当前正在执行备份或恢复任务，请等待完成后再修改配置"})
	}
	cloudBackupMu.Unlock()

	var cfg MobileCloudBackupConfig
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return cloudBackupJSON(MobileCloudBackupConfigureResult{OK: false, Error: "云端备份配置格式无效"})
	}
	if strings.TrimSpace(cfg.Region) == "" || strings.TrimSpace(cfg.Bucket) == "" ||
		strings.TrimSpace(cfg.AccessKeyID) == "" || strings.TrimSpace(cfg.AccessKeySecret) == "" {
		return cloudBackupJSON(MobileCloudBackupConfigureResult{OK: false, Error: "请完整填写 Region、Bucket 及 AccessKey 凭据"})
	}
	store, err := cloudBackupStoreFactory(mobileOSSConfig(cfg))
	if err != nil {
		return cloudBackupJSON(MobileCloudBackupConfigureResult{OK: false, Error: err.Error()})
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if checker, ok := store.(cloudBackupConnChecker); ok {
		if err := checker.CheckConnection(ctx, ""); err != nil {
			return cloudBackupJSON(MobileCloudBackupConfigureResult{OK: false, Error: "OSS 连接校验失败：" + err.Error()})
		}
	}

	repoID := strings.TrimSpace(cfg.RepoID)
	passphrase := cfg.Passphrase
	recoveryKey := strings.TrimSpace(cfg.RecoveryKey)
	existingMK, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(cfg.MasterKeyBase64))
	createdNewVault := false

	// 如果已有合法主密钥且未提供新密码/恢复密钥，核对云端 vault.json 后保留主密钥。
	if passphrase == "" && recoveryKey == "" && len(existingMK) == backuprepo.MasterKeySize && backuprepo.IsValidSafeID(repoID) {
		vaultCfg, loadErr := backuprepo.LoadVaultConfig(ctx, store, repoID)
		if loadErr != nil {
			return cloudBackupJSON(MobileCloudBackupConfigureResult{OK: false, Error: "读取云端仓库配置失败：" + loadErr.Error()})
		}
		// 仅保留已有已验证的主密钥
		if _, checkErr := backuprepo.ListSnapshots(ctx, store, repoID, existingMK); checkErr != nil && !errors.Is(checkErr, backuprepo.ErrNotFound) {
			return cloudBackupJSON(MobileCloudBackupConfigureResult{OK: false, Error: "已有主密钥校验失败，请重新输入恢复密码解锁"})
		}
		_ = vaultCfg
		return cloudBackupJSON(MobileCloudBackupConfigureResult{
			OK:              true,
			RepoID:          repoID,
			MasterKeyBase64: base64.StdEncoding.EncodeToString(existingMK),
			Message:         "云端加密仓库配置已保存。",
		})
	}

	if passphrase == "" && recoveryKey == "" {
		return cloudBackupJSON(MobileCloudBackupConfigureResult{OK: false, Error: "首次初始化或解锁仓库时请输入备份恢复密码或离线恢复密钥"})
	}
	if repoID == "" {
		if recoveryKey != "" {
			var bundle backuprepo.OfflineRecoveryBundle
			if uErr := json.Unmarshal([]byte(recoveryKey), &bundle); uErr == nil && backuprepo.IsValidSafeID(bundle.RepoID) {
				repoID = bundle.RepoID
			}
		}
		if repoID == "" {
			repoID, err = backuprepo.NewRepoID()
			if err != nil {
				return cloudBackupJSON(MobileCloudBackupConfigureResult{OK: false, Error: "生成仓库 ID 失败：" + err.Error()})
			}
		}
	}

	var masterKey []byte
	vaultCfg, loadErr := backuprepo.LoadVaultConfig(ctx, store, repoID)
	switch {
	case loadErr == nil:
		if recoveryKey != "" {
			masterKey, err = backuprepo.UnlockWithRecoveryKey(vaultCfg, recoveryKey)
		} else {
			masterKey, err = backuprepo.UnlockWithPassphrase(vaultCfg, passphrase)
		}
		if err != nil {
			return cloudBackupJSON(MobileCloudBackupConfigureResult{OK: false, Error: "解锁云端仓库失败，请检查恢复密码或离线恢复密钥"})
		}
	case errors.Is(loadErr, backuprepo.ErrNotFound):
		if passphrase == "" {
			return cloudBackupJSON(MobileCloudBackupConfigureResult{OK: false, Error: "云端尚无该仓库，创建新加密仓库必须设置恢复密码"})
		}
		_, masterKey, _, err = backuprepo.InitCloudVault(ctx, store, repoID, passphrase, cloudBackupKDFParams())
		if err != nil {
			return cloudBackupJSON(MobileCloudBackupConfigureResult{OK: false, Error: "初始化云端加密仓库失败：" + err.Error()})
		}
		createdNewVault = true
	default:
		return cloudBackupJSON(MobileCloudBackupConfigureResult{OK: false, Error: "读取云端仓库配置失败：" + loadErr.Error()})
	}

	msg := "云端加密仓库配置已保存并解锁。"
	if createdNewVault {
		msg = "已创建并解锁云端加密仓库，建议尽快在安全位置保存恢复密码与离线恢复密钥。"
	}
	return cloudBackupJSON(MobileCloudBackupConfigureResult{
		OK:              true,
		RepoID:          repoID,
		MasterKeyBase64: base64.StdEncoding.EncodeToString(masterKey),
		CreatedNewVault: createdNewVault,
		Message:         msg,
	})
}

// CloudBackupStartMobile 在移动端内核中异步启动一次独立增量备份（立即返回，不阻塞 WebView）。
func CloudBackupStartMobile(configJSON, memo string, fullCheck, force bool) string {
	if util.WorkspaceDir == "" {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "工作空间未初始化"})
	}
	var cfg MobileCloudBackupConfig
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "云端备份配置格式无效"})
	}
	masterKey, err := base64.StdEncoding.DecodeString(strings.TrimSpace(cfg.MasterKeyBase64))
	if err != nil || len(masterKey) != backuprepo.MasterKeySize || !backuprepo.IsValidSafeID(strings.TrimSpace(cfg.RepoID)) {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "请先完成阿里云 OSS 配置并解锁云端备份仓库"})
	}
	store, err := cloudBackupStoreFactory(mobileOSSConfig(cfg))
	if err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: err.Error()})
	}
	devID, devName, devOS := mobileDeviceInfo(cfg)
	engine, err := backuprepo.NewEngine(backuprepo.EngineOptions{
		WorkspaceDir: util.WorkspaceDir,
		RepoID:       strings.TrimSpace(cfg.RepoID),
		DeviceID:     devID,
		DeviceName:   devName,
		DeviceOS:     devOS,
		MasterKey:    masterKey,
		Store:        store,
	})
	if err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: err.Error()})
	}

	cloudBackupMu.Lock()
	if cloudRestoreRunning {
		cloudBackupMu.Unlock()
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "当前正在执行云端恢复任务，请等待完成后再备份"})
	}
	if cloudBackupRunning {
		cloudBackupMu.Unlock()
		return cloudBackupJSON(CloudBackupStatus{OK: true, Supported: true, Running: true, Message: "备份任务已在运行中。"})
	}
	cloudBackupRunning = true
	cloudBackupLastAt = time.Now().UnixMilli()
	cloudBackupLastErr = ""
	cloudBackupProg = backuprepo.BackupProgress{
		Phase:   "preparing",
		Message: "正在落盘编辑事务并生成本地一致性快照……",
	}
	cloudBackupMu.Unlock()

	if strings.TrimSpace(memo) == "" {
		memo = "Android 手动增量备份"
	}
	go runDesktopCloudBackupAsync(engine, store, memo, fullCheck, force)
	return cloudBackupJSON(CloudBackupStatus{
		OK:        true,
		Supported: true,
		Running:   true,
		Progress:  cloudBackupProg,
		Message:   "已启动手机端云端加密增量备份任务。",
	})
}

// CloudBackupListSnapshotsMobile 从云端读取并解密全部设备的快照历史清单。
func CloudBackupListSnapshotsMobile(configJSON, deviceFilter string) string {
	var cfg MobileCloudBackupConfig
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return cloudBackupJSON(CloudBackupSnapshotsResponse{OK: false, Error: "云端备份配置格式无效"})
	}
	masterKey, err := base64.StdEncoding.DecodeString(strings.TrimSpace(cfg.MasterKeyBase64))
	if err != nil || len(masterKey) != backuprepo.MasterKeySize || !backuprepo.IsValidSafeID(strings.TrimSpace(cfg.RepoID)) {
		return cloudBackupJSON(CloudBackupSnapshotsResponse{OK: false, Error: "请先完成阿里云 OSS 配置并解锁云端备份仓库"})
	}
	store, err := cloudBackupStoreFactory(mobileOSSConfig(cfg))
	if err != nil {
		return cloudBackupJSON(CloudBackupSnapshotsResponse{OK: false, Error: err.Error()})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	all, err := backuprepo.ListSnapshots(ctx, store, strings.TrimSpace(cfg.RepoID), masterKey)
	if err != nil {
		return cloudBackupJSON(CloudBackupSnapshotsResponse{OK: false, Error: "读取云端备份历史失败：" + err.Error()})
	}
	curDevID, _, _ := mobileDeviceInfo(cfg)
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

// CloudBackupRestoreStartMobile 在移动端异步启动隔离完整恢复到独立空目录（绝不覆盖当前正式工作空间）。
func CloudBackupRestoreStartMobile(configJSON, deviceID, snapshotID, targetDir, passphrase, recoveryKey string) string {
	deviceID = strings.TrimSpace(deviceID)
	snapshotID = strings.TrimSpace(snapshotID)
	targetDir = strings.TrimSpace(targetDir)
	if !backuprepo.IsValidSafeID(deviceID) || !backuprepo.IsValidSafeID(snapshotID) {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "无效的设备或快照标识"})
	}
	if targetDir == "" || !filepath.IsAbs(targetDir) {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "无效的恢复目标目录"})
	}
	if pathsOverlap(util.WorkspaceDir, targetDir) {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "为保护当前数据，禁止将历史备份恢复到当前工作空间或其父子目录"})
	}

	var cfg MobileCloudBackupConfig
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "云端备份配置格式无效"})
	}
	if !backuprepo.IsValidSafeID(strings.TrimSpace(cfg.RepoID)) {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "尚未配置云端备份仓库 ID"})
	}
	var masterKey []byte
	if passphrase == "" && strings.TrimSpace(recoveryKey) == "" {
		var decErr error
		masterKey, decErr = base64.StdEncoding.DecodeString(strings.TrimSpace(cfg.MasterKeyBase64))
		if decErr != nil || len(masterKey) != backuprepo.MasterKeySize {
			return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "当前仓库尚未解锁，请输入恢复密码或离线恢复密钥"})
		}
	}
	store, err := cloudBackupStoreFactory(mobileOSSConfig(cfg))
	if err != nil {
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: err.Error()})
	}

	cloudBackupMu.Lock()
	if cloudBackupRunning {
		cloudBackupMu.Unlock()
		return cloudBackupJSON(CloudBackupStatus{OK: false, Error: "当前正在执行云端备份任务，请等待完成后再恢复"})
	}
	if cloudRestoreRunning {
		cloudBackupMu.Unlock()
		return cloudBackupJSON(CloudBackupStatus{OK: true, Supported: true, RestoreRunning: true, Message: "恢复任务已在运行中。"})
	}
	cloudRestoreRunning = true
	cloudRestoreLastAt = time.Now().UnixMilli()
	cloudRestoreLastErr = ""
	cloudRestoreProg = backuprepo.RestoreProgress{
		Phase:   "preflight",
		Message: "正在预检手机存储空间、恢复凭据与快照清单……",
	}
	cloudBackupMu.Unlock()

	diskFn := cloudBackupDiskSpaceFn
	opts := backuprepo.RestoreOptions{
		Store:              store,
		RepoID:             strings.TrimSpace(cfg.RepoID),
		DeviceID:           deviceID,
		SnapshotID:         snapshotID,
		MasterKey:          masterKey,
		Passphrase:         passphrase,
		RecoveryKey:        strings.TrimSpace(recoveryKey),
		TargetWorkspaceDir: targetDir,
		DiskSpaceFn:        diskFn,
		OnProgress: func(p backuprepo.RestoreProgress) {
			cloudBackupMu.Lock()
			cloudRestoreProg = p
			cloudBackupMu.Unlock()
		},
	}
	go runDesktopCloudRestoreAsync(opts)
	return cloudBackupJSON(CloudBackupStatus{
		OK:              true,
		Supported:       true,
		RestoreRunning:  true,
		RestoreProgress: cloudRestoreProg,
		Message:         "已启动隔离恢复任务。",
	})
}

// CloudBackupFormatRecoveryKeyMobile 供 Android 原生层基于 Keystore 解封的主密钥生成离线恢复密钥文本。
func CloudBackupFormatRecoveryKeyMobile(repoID, masterKeyBase64 string) string {
	mk, err := base64.StdEncoding.DecodeString(strings.TrimSpace(masterKeyBase64))
	if err != nil || len(mk) != backuprepo.MasterKeySize {
		return ""
	}
	out, err := backuprepo.FormatOfflineRecoveryKey(strings.TrimSpace(repoID), mk)
	if err != nil {
		return ""
	}
	return out
}

// CloudBackupIsLANIsolated 返回当前工作空间是否处于云端恢复副本局域网同步隔离状态。
func CloudBackupIsLANIsolated() bool {
	return backuprepo.IsLANIsolated(util.WorkspaceDir)
}
