// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package backuprepo

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestWindowsDPAPISecretAndConfigStore(t *testing.T) {
	if !LocalSecretProtectionSupported() {
		t.Skip("DPAPI test only runs on Windows")
	}

	plain := []byte("super-secret-ak-and-master-key-payload")
	cipher, err := ProtectLocalSecret(plain)
	if err != nil {
		t.Fatalf("ProtectLocalSecret failed: %v", err)
	}
	if bytes.Contains(cipher, plain) {
		t.Fatal("DPAPI ciphertext leaked plaintext")
	}
	got, err := UnprotectLocalSecret(cipher)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("UnprotectLocalSecret mismatch: err=%v got=%q", err, got)
	}

	// 篡改密文应解密失败
	bad := append([]byte(nil), cipher...)
	bad[len(bad)-1] ^= 0xFF
	if _, err := UnprotectLocalSecret(bad); !errors.Is(err, ErrCorruptObject) {
		t.Fatalf("expected ErrCorruptObject on tampered DPAPI blob, got %v", err)
	}

	// 完整桌面配置保存、脱敏、防明文落盘与离线恢复密钥导出测试
	cfgDir := t.TempDir()
	mk := bytes.Repeat([]byte{0x42}, MasterKeySize)
	cfg := DesktopConfig{
		DesktopPublicConfig: DesktopPublicConfig{
			Region:    "cn-chengdu",
			Endpoint:  "oss-cn-chengdu.aliyuncs.com",
			Bucket:    "demo-bucket",
			KeyPrefix: "youthlite-backup-test/demo",
			RepoID:    "repo-dpapi-test",
		},
		Secrets: DesktopSecrets{
			AccessKeyID:     "LTAI5tSecretAccessKey1234",
			AccessKeySecret: "VerySecretKeyValue987654321000",
			MasterKeyBase64: base64.StdEncoding.EncodeToString(mk),
		},
	}
	if err := SaveDesktopConfig(cfgDir, cfg); err != nil {
		t.Fatalf("SaveDesktopConfig failed: %v", err)
	}

	rawOnDisk, err := os.ReadFile(DesktopConfigFilePath(cfgDir))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{cfg.Secrets.AccessKeyID, cfg.Secrets.AccessKeySecret, cfg.Secrets.MasterKeyBase64} {
		if bytes.Contains(rawOnDisk, []byte(secret)) {
			t.Fatalf("plaintext secret %q leaked into %s", secret, DesktopConfigFilePath(cfgDir))
		}
	}

	loaded, err := LoadDesktopConfig(cfgDir)
	if err != nil || loaded == nil {
		t.Fatalf("LoadDesktopConfig failed: %v", err)
	}
	if !loaded.HasCredentials || !loaded.VaultUnlocked {
		t.Fatalf("expected HasCredentials & VaultUnlocked, got %+v", loaded.DesktopPublicConfig)
	}
	if loaded.AccessKeyIDHint != "LTAI5t***1234" {
		t.Fatalf("unexpected masked AK hint: %q", loaded.AccessKeyIDHint)
	}
	if loaded.Secrets.AccessKeyID != cfg.Secrets.AccessKeyID || loaded.Secrets.AccessKeySecret != cfg.Secrets.AccessKeySecret {
		t.Fatal("loaded secrets mismatch")
	}
	gotMK, err := loaded.MasterKeyBytes()
	if err != nil || !bytes.Equal(gotMK, mk) {
		t.Fatalf("loaded master key mismatch: %v", err)
	}
	recKey, err := loaded.ExportOfflineRecoveryKey()
	if err != nil || !strings.Contains(recKey, "repo-dpapi-test") {
		t.Fatalf("ExportOfflineRecoveryKey failed: err=%v key=%q", err, recKey)
	}
}
