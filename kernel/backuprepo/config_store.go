// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package backuprepo

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const desktopConfigFileName = "config.dpapi.json"

// DesktopPublicConfig 是可安全展示在桌面设置页的云端备份配置（不含任何明文密钥）。
type DesktopPublicConfig struct {
	Version         int    `json:"version"`
	Region          string `json:"region"`
	Endpoint        string `json:"endpoint"`
	Bucket          string `json:"bucket"`
	KeyPrefix       string `json:"keyPrefix,omitempty"`
	RepoID          string `json:"repoID,omitempty"`
	AccessKeyIDHint string `json:"accessKeyIdHint,omitempty"`
	HasCredentials  bool   `json:"hasCredentials"`
	VaultUnlocked   bool   `json:"vaultUnlocked"`
	UpdatedAt       int64  `json:"updatedAt,omitempty"`
}

// DesktopSecrets 仅经系统安全存储（Windows DPAPI）加密后落盘，绝不以明文返回前端或写入笔记。
type DesktopSecrets struct {
	AccessKeyID     string `json:"accessKeyId"`
	AccessKeySecret string `json:"accessKeySecret"`
	MasterKeyBase64 string `json:"masterKeyBase64,omitempty"`
}

// DesktopConfig 是内存中解封后的完整桌面云端备份配置。
type DesktopConfig struct {
	DesktopPublicConfig
	Secrets DesktopSecrets
}

type persistedDesktopConfig struct {
	Version         int    `json:"version"`
	Region          string `json:"region"`
	Endpoint        string `json:"endpoint"`
	Bucket          string `json:"bucket"`
	KeyPrefix       string `json:"keyPrefix,omitempty"`
	RepoID          string `json:"repoID,omitempty"`
	AccessKeyIDHint string `json:"accessKeyIdHint,omitempty"`
	ProtectedBlob   string `json:"protectedBlob"` // base64(DPAPI(json(DesktopSecrets)))
	UpdatedAt       int64  `json:"updatedAt"`
}

// MaskAccessKeyID 返回仅展示首尾少量字符的脱敏提示，防止泄露完整 AccessKey ID。
func MaskAccessKeyID(ak string) string {
	ak = strings.TrimSpace(ak)
	if ak == "" {
		return ""
	}
	if len(ak) <= 8 {
		return ak[:min(2, len(ak))] + "***"
	}
	return ak[:6] + "***" + ak[len(ak)-4:]
}

// DesktopConfigFilePath 返回配置目录中的 DPAPI 配置文件路径。
func DesktopConfigFilePath(configDir string) string {
	return filepath.Join(configDir, desktopConfigFileName)
}

// SaveDesktopConfig 使用本机系统安全存储加密保存 OSS 凭据与主密钥，原子写入 configDir/config.dpapi.json。
func SaveDesktopConfig(configDir string, cfg DesktopConfig) error {
	if strings.TrimSpace(configDir) == "" {
		return errors.New("config directory is required")
	}
	if !LocalSecretProtectionSupported() {
		return errors.New("当前系统不支持 DPAPI 本机凭据保护")
	}
	if err := os.MkdirAll(configDir, 0700); err != nil {
		return err
	}
	secretRaw, err := json.Marshal(cfg.Secrets)
	if err != nil {
		return err
	}
	defer zeroBytes(secretRaw)

	protected, err := ProtectLocalSecret(secretRaw)
	if err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	persisted := persistedDesktopConfig{
		Version:         FormatVersion,
		Region:          strings.TrimSpace(cfg.Region),
		Endpoint:        strings.TrimSpace(cfg.Endpoint),
		Bucket:          strings.TrimSpace(cfg.Bucket),
		KeyPrefix:       strings.Trim(strings.TrimSpace(cfg.KeyPrefix), "/"),
		RepoID:          strings.TrimSpace(cfg.RepoID),
		AccessKeyIDHint: MaskAccessKeyID(cfg.Secrets.AccessKeyID),
		ProtectedBlob:   base64.StdEncoding.EncodeToString(protected),
		UpdatedAt:       now,
	}
	raw, err := json.MarshalIndent(persisted, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(DesktopConfigFilePath(configDir), raw, 0600)
}

// LoadDesktopConfig 读取并解密本机 DPAPI 配置文件；不存在时返回 nil, nil。
func LoadDesktopConfig(configDir string) (*DesktopConfig, error) {
	if strings.TrimSpace(configDir) == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(DesktopConfigFilePath(configDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var persisted persistedDesktopConfig
	if err := json.Unmarshal(raw, &persisted); err != nil {
		return nil, fmt.Errorf("%w: parse desktop cloud backup config: %v", ErrCorruptObject, err)
	}
	if persisted.Version != FormatVersion {
		return nil, fmt.Errorf("%w: unsupported desktop config version %d", ErrCorruptObject, persisted.Version)
	}
	blob, err := base64.StdEncoding.DecodeString(persisted.ProtectedBlob)
	if err != nil {
		return nil, fmt.Errorf("%w: decode protected blob: %v", ErrCorruptObject, err)
	}
	secretRaw, err := UnprotectLocalSecret(blob)
	if err != nil {
		return nil, err
	}
	defer zeroBytes(secretRaw)

	var secrets DesktopSecrets
	if err := json.Unmarshal(secretRaw, &secrets); err != nil {
		return nil, fmt.Errorf("%w: parse decrypted secrets: %v", ErrCorruptObject, err)
	}
	masterKey, _ := base64.StdEncoding.DecodeString(secrets.MasterKeyBase64)
	out := &DesktopConfig{
		DesktopPublicConfig: DesktopPublicConfig{
			Version:         persisted.Version,
			Region:          persisted.Region,
			Endpoint:        persisted.Endpoint,
			Bucket:          persisted.Bucket,
			KeyPrefix:       persisted.KeyPrefix,
			RepoID:          persisted.RepoID,
			AccessKeyIDHint: persisted.AccessKeyIDHint,
			HasCredentials:  secrets.AccessKeyID != "" && secrets.AccessKeySecret != "",
			VaultUnlocked:   persisted.RepoID != "" && len(masterKey) == MasterKeySize,
			UpdatedAt:       persisted.UpdatedAt,
		},
		Secrets: secrets,
	}
	zeroBytes(masterKey)
	return out, nil
}

// MasterKeyBytes 解码配置中已解锁的 32 字节主密钥。
func (c *DesktopConfig) MasterKeyBytes() ([]byte, error) {
	if c == nil || c.Secrets.MasterKeyBase64 == "" {
		return nil, ErrInvalidCredentials
	}
	mk, err := base64.StdEncoding.DecodeString(c.Secrets.MasterKeyBase64)
	if err != nil || len(mk) != MasterKeySize {
		return nil, ErrInvalidCredentials
	}
	return mk, nil
}

// SetMasterKey 将 32 字节主密钥编码进桌面配置（保存时将由 DPAPI 加密）。
func (c *DesktopConfig) SetMasterKey(masterKey []byte) error {
	if len(masterKey) != MasterKeySize {
		return fmt.Errorf("master key must be %d bytes", MasterKeySize)
	}
	c.Secrets.MasterKeyBase64 = base64.StdEncoding.EncodeToString(masterKey)
	c.VaultUnlocked = c.RepoID != ""
	return nil
}

// ExportOfflineRecoveryKey 基于已解封的本机主密钥生成离线恢复密钥 JSON 字符串。
func (c *DesktopConfig) ExportOfflineRecoveryKey() (string, error) {
	if c == nil || !IsValidSafeID(c.RepoID) {
		return "", errors.New("备份仓库尚未初始化")
	}
	mk, err := c.MasterKeyBytes()
	if err != nil {
		return "", errors.New("备份仓库尚未解锁")
	}
	defer zeroBytes(mk)
	return FormatOfflineRecoveryKey(c.RepoID, mk)
}

func zeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
