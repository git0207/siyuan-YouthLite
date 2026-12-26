// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package backuprepo

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const lanIsolationRelativePath = "backup-repo/lan-isolation.json"

// LANIsolationState 持久化在恢复出来的工作空间内，防止工作空间之外的局域网配对文件自动同步旧副本。
type LANIsolationState struct {
	Version          int    `json:"version"`
	Isolated         bool   `json:"isolated"`
	SourceRepoID     string `json:"sourceRepoID"`
	SourceDeviceID   string `json:"sourceDeviceID"`
	SourceSnapshotID string `json:"sourceSnapshotID"`
	SourceIndexID    string `json:"sourceIndexID"`
	RestoredAt       int64  `json:"restoredAt"`
	Reason           string `json:"reason"`
}

// LANIsolationFilePath 返回工作空间内局域网隔离状态文件路径。
func LANIsolationFilePath(workspaceDir string) string {
	return filepath.Join(workspaceDir, filepath.FromSlash(lanIsolationRelativePath))
}

// MarkLANIsolated 原子写入工作空间级局域网同步隔离标记。
func MarkLANIsolated(workspaceDir string, state LANIsolationState) error {
	if workspaceDir == "" {
		return errors.New("workspace directory is empty")
	}
	if state.Version == 0 {
		state.Version = FormatVersion
	}
	state.Isolated = true
	if state.RestoredAt == 0 {
		state.RestoredAt = time.Now().UnixMilli()
	}
	if state.Reason == "" {
		state.Reason = "restored_from_cloud_backup"
	}
	target := LANIsolationFilePath(workspaceDir)
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(target, raw, 0600)
}

// ReadLANIsolation 读取工作空间的局域网隔离状态。不存在时返回 nil, nil。
func ReadLANIsolation(workspaceDir string) (*LANIsolationState, error) {
	if workspaceDir == "" {
		return nil, nil
	}
	target := LANIsolationFilePath(workspaceDir)
	raw, err := os.ReadFile(target)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var st LANIsolationState
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, fmt.Errorf("%w: invalid lan-isolation marker: %v", ErrCorruptObject, err)
	}
	return &st, nil
}

// IsLANIsolated 返回当前工作空间是否处于恢复隔离状态。
// 采用 fail-closed 策略：若隔离标记文件存在但损坏或无法读取，仍按隔离处理以保护数据。
func IsLANIsolated(workspaceDir string) bool {
	st, err := ReadLANIsolation(workspaceDir)
	if err != nil {
		return true
	}
	return st != nil && st.Isolated
}

// CheckLANAllowed 供内核局域网同步入口统一调用，禁止恢复副本在未解除隔离前执行自动或手动同步。
func CheckLANAllowed(workspaceDir string) error {
	st, err := ReadLANIsolation(workspaceDir)
	if err != nil {
		return fmt.Errorf("%w（隔离状态文件读取失败：%v）", ErrRestoreLANIsolated, err)
	}
	if st != nil && st.Isolated {
		return ErrRestoreLANIsolated
	}
	return nil
}

// ClearLANIsolation 在用户核对恢复数据并明确确认后移除工作空间级局域网同步隔离标记。
func ClearLANIsolation(workspaceDir string) error {
	if workspaceDir == "" {
		return errors.New("workspace directory is empty")
	}
	err := os.Remove(LANIsolationFilePath(workspaceDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func writeFileAtomic(target string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".atomic-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Chmod(tmpPath, perm); err != nil {
		return err
	}
	_ = os.Remove(target)
	if err = os.Rename(tmpPath, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}
