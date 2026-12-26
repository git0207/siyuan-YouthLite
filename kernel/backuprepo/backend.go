// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package backuprepo

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
)

const (
	// CloudRootPrefix 是所有备份仓库在云端对象存储（或本地模拟云端）中的统一根前缀。
	CloudRootPrefix = "youthlite-backup"
	// FormatVersion 是当前备份仓库布局与加密封装版本号。
	FormatVersion = 1
)

var (
	ErrNotFound           = errors.New("backup object not found")
	ErrAlreadyExists      = errors.New("backup object already exists")
	ErrAccessDenied       = errors.New("backup storage access denied")
	ErrTimeout            = errors.New("backup storage request timed out")
	ErrInvalidKey         = errors.New("invalid backup object key")
	ErrInvalidID          = errors.New("invalid backup identifier")
	ErrInvalidCredentials = errors.New("invalid backup passphrase or recovery key")
	ErrCorruptObject      = errors.New("corrupt backup object")
	ErrMissingObject      = errors.New("missing backup object")
	ErrTargetNotEmpty       = errors.New("restore target workspace already exists and is not empty")
	ErrInsufficientDiskSpace = errors.New("目标磁盘可用空间不足，已中止恢复以保护现有数据")
	ErrEmptyWorkspace       = errors.New("workspace data directory has no files to back up")
	ErrRestoreLANIsolated = errors.New("当前工作空间来自云端恢复副本，已隔离局域网同步；请核对数据并明确解除隔离后再同步")
)

// ObjectMeta 描述云端对象的键与字节大小。
type ObjectMeta struct {
	Key  string
	Size int64
}

// PutOptions 控制对象上传行为，用于映射 OSS 原生防覆盖等能力。
type PutOptions struct {
	ForbidOverwrite bool
}

// ObjectStore 抽象远端对象存储接口。第 25 步由 LocalDirStore 实现，第 26 步由阿里云 OSS Go SDK V2 实现。
type ObjectStore interface {
	Exists(ctx context.Context, key string) (bool, error)
	Stat(ctx context.Context, key string) (ObjectMeta, error)
	Put(ctx context.Context, key string, data []byte, opts PutOptions) error
	Get(ctx context.Context, key string) ([]byte, error)
	List(ctx context.Context, prefix string) ([]ObjectMeta, error)
	Delete(ctx context.Context, key string) error
}

var safeIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// IsValidHex40 判断字符串是否为 Dejavu 使用的 40 位小写/十六进制 SHA-1 对象 ID。
func IsValidHex40(id string) bool {
	if len(id) != 40 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

// IsValidSafeID 校验仓库 ID、设备 ID 或快照 ID，防止路径穿越与非法字符。
func IsValidSafeID(id string) bool {
	return safeIDPattern.MatchString(id) && id != "." && id != ".."
}

// ValidateCloudKey 校验对象键必须是规范的相对斜杠路径，不包含目录穿越或空段。
func ValidateCloudKey(key string) error {
	if key == "" || strings.HasPrefix(key, "/") || strings.HasSuffix(key, "/") || strings.ContainsAny(key, "\\:\x00") {
		return fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	if path.Clean(key) != key {
		return fmt.Errorf("%w: non-canonical %q", ErrInvalidKey, key)
	}
	for _, seg := range strings.Split(key, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("%w: illegal segment in %q", ErrInvalidKey, key)
		}
	}
	return nil
}

// ValidateCloudPrefix 校验列举前缀。允许空前缀或以 "/" 结尾的规范前缀。
func ValidateCloudPrefix(prefix string) error {
	if prefix == "" {
		return nil
	}
	trimmed := strings.TrimSuffix(prefix, "/")
	return ValidateCloudKey(trimmed)
}

func repoPrefix(repoID string) (string, error) {
	if !IsValidSafeID(repoID) {
		return "", fmt.Errorf("%w: repoID %q", ErrInvalidID, repoID)
	}
	return CloudRootPrefix + "/" + repoID, nil
}

// VaultConfigKey 返回仓库加密配置对象路径：youthlite-backup/<repoID>/config/vault.json
func VaultConfigKey(repoID string) (string, error) {
	p, err := repoPrefix(repoID)
	if err != nil {
		return "", err
	}
	return p + "/config/vault.json", nil
}

// CloudObjectKey 返回共享 Dejavu 对象路径：youthlite-backup/<repoID>/objects/<id[:2]>/<id[2:]>
func CloudObjectKey(repoID, objectID string) (string, error) {
	p, err := repoPrefix(repoID)
	if err != nil {
		return "", err
	}
	if !IsValidHex40(objectID) {
		return "", fmt.Errorf("%w: objectID %q", ErrInvalidID, objectID)
	}
	return p + "/objects/" + objectID[:2] + "/" + objectID[2:], nil
}

// CloudIndexKey 返回加密快照索引路径：youthlite-backup/<repoID>/indexes/<indexID>
func CloudIndexKey(repoID, indexID string) (string, error) {
	p, err := repoPrefix(repoID)
	if err != nil {
		return "", err
	}
	if !IsValidHex40(indexID) {
		return "", fmt.Errorf("%w: indexID %q", ErrInvalidID, indexID)
	}
	return p + "/indexes/" + indexID, nil
}

// CloudSnapshotKey 返回设备独立快照清单路径：youthlite-backup/<repoID>/snapshots/<deviceID>/<snapshotID>.json
func CloudSnapshotKey(repoID, deviceID, snapshotID string) (string, error) {
	p, err := repoPrefix(repoID)
	if err != nil {
		return "", err
	}
	if !IsValidSafeID(deviceID) {
		return "", fmt.Errorf("%w: deviceID %q", ErrInvalidID, deviceID)
	}
	if !IsValidSafeID(snapshotID) {
		return "", fmt.Errorf("%w: snapshotID %q", ErrInvalidID, snapshotID)
	}
	return p + "/snapshots/" + deviceID + "/" + snapshotID + ".json", nil
}

// CloudSnapshotsPrefix 返回所有设备快照的列举前缀。
func CloudSnapshotsPrefix(repoID string) (string, error) {
	p, err := repoPrefix(repoID)
	if err != nil {
		return "", err
	}
	return p + "/snapshots/", nil
}
