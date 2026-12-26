// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package apicontract

// YouthCloudBackupConfigRequest 用于桌面端测试连接、保存 DPAPI 凭据并初始化或解锁云端加密备份仓库。
type YouthCloudBackupConfigRequest struct {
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

// YouthCloudBackupStartRequest 启动一次异步手动增量备份或续传上次未发布的快照。
type YouthCloudBackupStartRequest struct {
	Memo      string `json:"memo"`
	FullCheck bool   `json:"fullCheck"`
	Force     bool   `json:"force"`
}

// YouthCloudBackupExportRecoveryRequest 指定由本机内核直接写出离线恢复密钥的目标文件路径。
type YouthCloudBackupExportRecoveryRequest struct {
	TargetPath string `json:"targetPath"`
}
