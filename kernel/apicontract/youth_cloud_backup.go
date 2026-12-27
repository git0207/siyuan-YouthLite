// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package apicontract

// YouthCloudBackupConfigRequest 用于桌面端测试连接、保存 DPAPI 凭据并初始化或解锁云端加密备份仓库。
type YouthCloudBackupConfigRequest struct {
	Region          string `json:"region,omitempty" api:"optional"`
	Endpoint        string `json:"endpoint,omitempty" api:"optional"`
	Bucket          string `json:"bucket,omitempty" api:"optional"`
	AccessKeyID     string `json:"accessKeyId,omitempty" api:"optional"`
	AccessKeySecret string `json:"accessKeySecret,omitempty" api:"optional"`
	KeyPrefix       string `json:"keyPrefix,omitempty" api:"optional"`
	RepoID          string `json:"repoID,omitempty" api:"optional"`
	Passphrase      string `json:"passphrase,omitempty" api:"optional"`
	RecoveryKey     string `json:"recoveryKey,omitempty" api:"optional"`
}

// YouthCloudBackupStartRequest 启动一次异步手动增量备份或续传上次未发布的快照。
type YouthCloudBackupStartRequest struct {
	Memo      string `json:"memo,omitempty" api:"optional"`
	FullCheck bool   `json:"fullCheck,omitempty" api:"optional"`
	Force     bool   `json:"force,omitempty" api:"optional"`
}

// YouthCloudBackupExportRecoveryRequest 指定由本机内核直接写出离线恢复密钥的目标文件路径。
type YouthCloudBackupExportRecoveryRequest struct {
	TargetPath string `json:"targetPath"`
}

type YouthCloudRetentionRequest struct {
	Payload string `json:"payload"`
}

// YouthCloudBackupSnapshotsRequest 按设备或系统筛选云端备份历史列表。
type YouthCloudBackupSnapshotsRequest struct {
	DeviceFilter string `json:"deviceFilter,omitempty" api:"optional"`
}

// YouthCloudBackupRestoreRequest 发起一次隔离完整恢复到独立空目录。
type YouthCloudBackupRestoreRequest struct {
	DeviceID    string `json:"deviceID"`
	SnapshotID  string `json:"snapshotID"`
	TargetDir   string `json:"targetDir"`
	Passphrase  string `json:"passphrase,omitempty" api:"optional"`
	RecoveryKey string `json:"recoveryKey,omitempty" api:"optional"`
}

// YouthCloudBackupClearIsolationRequest 在用户核对恢复副本后显式解除当前工作空间的同步隔离。
type YouthCloudBackupClearIsolationRequest struct {
	Confirm bool `json:"confirm"`
}

// YouthOSSSyncRunRequest 在桌面端触发一次阿里云 OSS 加密双向同步（可附带冲突账本裁决列表 JSON）。
type YouthOSSSyncRunRequest struct {
	DecisionsJSON string `json:"decisionsJson,omitempty" api:"optional"`
}

// YouthOSSSyncReadRecoveryRequest 读取指定冲突票据对应的三版本账本备份。
type YouthOSSSyncReadRecoveryRequest struct {
	Ticket string `json:"ticket"`
}
