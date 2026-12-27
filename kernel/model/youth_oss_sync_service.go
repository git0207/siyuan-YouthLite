// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package model

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"

	"github.com/siyuan-note/logging"
	"github.com/siyuan-note/siyuan/kernel/backuprepo"
	"github.com/siyuan-note/siyuan/kernel/util"
)

// OSSSyncStatusInfo 返回当前设备的阿里云 OSS 双向同步就绪状态（不含任何明文凭据）。
type OSSSyncStatusInfo struct {
	OK            bool   `json:"ok"`
	Supported     bool   `json:"supported"`
	Configured    bool   `json:"configured"`
	VaultUnlocked bool   `json:"vaultUnlocked"`
	Isolated      bool   `json:"isolated"`
	RepoID        string `json:"repoID,omitempty"`
	HeadSeq       int    `json:"headSeq,omitempty"`
	LastSyncAt    int64  `json:"lastSyncAt,omitempty"`
	Error         string `json:"error,omitempty"`
}

type ossSyncRunResponse struct {
	OSSSyncResult
	Error string `json:"Error,omitempty"`
}

func ossSyncJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return `{"ok":false,"Error":"encode OSS sync JSON failed"}`
	}
	return string(b)
}

// OSSSyncStatusDesktop 返回桌面端阿里云 OSS 双向同步的就绪状态与本地序列进度（不发起网络请求）。
func OSSSyncStatusDesktop() string {
	supported := backuprepo.LocalSecretProtectionSupported()
	cfgDir, err := desktopCloudBackupConfigDir()
	if err != nil {
		return ossSyncJSON(OSSSyncStatusInfo{OK: false, Supported: supported, Error: "无法定位本机云端配置目录"})
	}
	cfg, err := backuprepo.LoadDesktopConfig(cfgDir)
	if err != nil {
		return ossSyncJSON(OSSSyncStatusInfo{OK: false, Supported: supported, Error: "读取云端凭据配置失败：" + err.Error()})
	}
	st := OSSSyncStatusInfo{
		OK:        true,
		Supported: supported,
		Isolated:  backuprepo.IsLANIsolated(util.WorkspaceDir),
	}
	if cfg != nil {
		st.Configured = cfg.Region != "" && cfg.Bucket != "" && cfg.HasCredentials
		st.VaultUnlocked = st.Configured && cfg.VaultUnlocked
		st.RepoID = cfg.RepoID
	}
	if localSt := readOSSSyncLocalState(util.WorkspaceDir, st.RepoID); localSt != nil && localSt.RepoID == st.RepoID && st.RepoID != "" {
		st.HeadSeq = localSt.HeadSeq
		st.LastSyncAt = localSt.LastSyncAt
	}
	return ossSyncJSON(st)
}

// OSSSyncRunDesktop 在桌面端内核内执行一次阿里云 OSS 加密双向同步。
func OSSSyncRunDesktop(decisionsJSON string) string {
	var decisions []string
	if strings.TrimSpace(decisionsJSON) != "" {
		if err := json.Unmarshal([]byte(decisionsJSON), &decisions); err != nil {
			return `{"Error":"invalid OSS sync decisions JSON"}`
		}
	}
	cfgDir, err := desktopCloudBackupConfigDir()
	if err != nil {
		return ossSyncJSON(ossSyncRunResponse{Error: "无法定位本机云端配置目录"})
	}
	cfg, err := backuprepo.LoadDesktopConfig(cfgDir)
	if err != nil {
		return ossSyncJSON(ossSyncRunResponse{Error: "读取云端凭据配置失败：" + err.Error()})
	}
	if cfg == nil || !cfg.HasCredentials || !cfg.VaultUnlocked {
		return ossSyncJSON(ossSyncRunResponse{Error: "请先在云端加密备份区配置阿里云 OSS 并解锁仓库"})
	}
	masterKey, err := cfg.MasterKeyBytes()
	if err != nil {
		return ossSyncJSON(ossSyncRunResponse{Error: "解密仓库主密钥失败：" + err.Error()})
	}
	ossCfg := buildOSSConfigFromDesktop(cfg)
	store, err := cloudBackupStoreFactory(ossCfg)
	if err != nil {
		return ossSyncJSON(ossSyncRunResponse{Error: err.Error()})
	}
	devID, devName, devOS := currentBackupDeviceInfo()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	res, err := SyncOSSWorkspaceInProcess(ctx, OSSSyncOptions{
		Store:      store,
		RepoID:     cfg.RepoID,
		MasterKey:  masterKey,
		DeviceID:   devID,
		DeviceName: devName,
		DeviceOS:   devOS,
		Decisions:  decisions,
	})
	out := ossSyncRunResponse{OSSSyncResult: res}
	if err != nil {
		logging.LogErrorf("desktop OSS bidirectional sync failed: %s", err)
		out.Error = err.Error()
	}
	return ossSyncJSON(out)
}

// OSSSyncReadRecoveryDesktop 返回桌面端 OSS 同步账本冲突的三版本备份。
func OSSSyncReadRecoveryDesktop(ticket string) string {
	return ReadOSSSyncRecovery(util.WorkspaceDir, ticket)
}

// OSSSyncStatusMobile 返回移动端阿里云 OSS 双向同步的就绪状态（不发起网络请求）。
func OSSSyncStatusMobile(publicConfigJSON string) string {
	var pub backuprepo.DesktopPublicConfig
	if strings.TrimSpace(publicConfigJSON) != "" {
		_ = json.Unmarshal([]byte(publicConfigJSON), &pub)
	}
	st := OSSSyncStatusInfo{
		OK:            true,
		Supported:     true,
		Configured:    pub.Region != "" && pub.Bucket != "" && pub.HasCredentials,
		VaultUnlocked: pub.Region != "" && pub.Bucket != "" && pub.HasCredentials && pub.VaultUnlocked,
		Isolated:      backuprepo.IsLANIsolated(util.WorkspaceDir),
		RepoID:        pub.RepoID,
	}
	if localSt := readOSSSyncLocalState(util.WorkspaceDir, pub.RepoID); localSt != nil && localSt.RepoID == pub.RepoID {
		st.HeadSeq = localSt.HeadSeq
		st.LastSyncAt = localSt.LastSyncAt
	}
	return ossSyncJSON(st)
}

// OSSSyncRunMobile 在移动端内核内执行一次阿里云 OSS 加密双向同步（凭据仅单次传入内存，不落盘）。
func OSSSyncRunMobile(configJSON, decisionsJSON string) string {
	var decisions []string
	if strings.TrimSpace(decisionsJSON) != "" {
		if err := json.Unmarshal([]byte(decisionsJSON), &decisions); err != nil {
			return `{"Error":"invalid OSS sync decisions JSON"}`
		}
	}
	var cfg MobileCloudBackupConfig
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return ossSyncJSON(ossSyncRunResponse{Error: "云端同步配置格式无效"})
	}
	masterKey, err := base64.StdEncoding.DecodeString(strings.TrimSpace(cfg.MasterKeyBase64))
	if err != nil || len(masterKey) != backuprepo.MasterKeySize || !backuprepo.IsValidSafeID(strings.TrimSpace(cfg.RepoID)) {
		return ossSyncJSON(ossSyncRunResponse{Error: "请先完成阿里云 OSS 配置并解锁云端加密仓库"})
	}
	store, err := cloudBackupStoreFactory(mobileOSSConfig(cfg))
	if err != nil {
		return ossSyncJSON(ossSyncRunResponse{Error: err.Error()})
	}
	devID, devName, devOS := mobileDeviceInfo(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	res, err := SyncOSSWorkspaceInProcess(ctx, OSSSyncOptions{
		Store:      store,
		RepoID:     strings.TrimSpace(cfg.RepoID),
		MasterKey:  masterKey,
		DeviceID:   devID,
		DeviceName: devName,
		DeviceOS:   devOS,
		Decisions:  decisions,
	})
	out := ossSyncRunResponse{OSSSyncResult: res}
	if err != nil {
		logging.LogErrorf("mobile OSS bidirectional sync failed: %s", err)
		out.Error = err.Error()
	}
	return ossSyncJSON(out)
}

// OSSSyncReadRecoveryMobile 返回移动端 OSS 同步账本冲突的三版本备份。
func OSSSyncReadRecoveryMobile(ticket string) string {
	return ReadOSSSyncRecovery(util.WorkspaceDir, ticket)
}
