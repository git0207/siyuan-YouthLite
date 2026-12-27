// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package model

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/siyuan-note/siyuan/kernel/backuprepo"
)

func discoverCloudVaults(ctx context.Context, store backuprepo.ObjectStore) CloudBackupStatus {
	var ids []string
	var err error
	if oss, ok := store.(*backuprepo.OSSStore); ok {
		ids, err = oss.ListVaultIDs(ctx)
	} else {
		prefix := backuprepo.CloudRootPrefix + "/"
		var items []backuprepo.ObjectMeta
		items, err = store.List(ctx, prefix)
		for _, item := range items {
			id, _, _ := strings.Cut(strings.TrimPrefix(item.Key, prefix), "/")
			if key, e := backuprepo.VaultConfigKey(id); e == nil && item.Key == key {
				ids = append(ids, id)
			}
		}
	}
	if err != nil {
		return CloudBackupStatus{Error: "查询云端仓库失败：" + err.Error()}
	}
	return CloudBackupStatus{OK: true, Supported: true, RepoIDs: ids, Message: "连接成功，已查询云端仓库。"}
}

// 只有确认当前前缀没有仓库时才自动创建。切换时必须解锁已存在的目标，避免输错 ID 后误建。
func openCloudVault(ctx context.Context, store backuprepo.ObjectStore, id, previous, passphrase, recovery string) (string, []byte, CloudBackupStatus) {
	if id == "" && recovery != "" {
		var bundle backuprepo.OfflineRecoveryBundle
		if json.Unmarshal([]byte(recovery), &bundle) != nil || !backuprepo.IsValidSafeID(bundle.RepoID) {
			return "", nil, CloudBackupStatus{Error: "离线恢复密钥格式无效"}
		}
		id = bundle.RepoID
	}
	create := false
	if id == "" {
		st := discoverCloudVaults(ctx, store)
		if !st.OK {
			return "", nil, st
		}
		if len(st.RepoIDs) > 1 || (previous != "" && len(st.RepoIDs) == 1 && previous != st.RepoIDs[0]) {
			return "", nil, CloudBackupStatus{RepoIDs: st.RepoIDs, Error: "请选择要接入的云端仓库，再保存并解锁。"}
		}
		if len(st.RepoIDs) == 1 {
			id = st.RepoIDs[0]
		} else if previous == "" {
			create = true
		}
	}
	if passphrase == "" && recovery == "" {
		return "", nil, CloudBackupStatus{Error: "首次初始化或切换仓库时请输入备份恢复密码或离线恢复密钥"}
	}
	if create {
		cfg, mk, _, err := backuprepo.InitCloudVault(ctx, store, "", passphrase, cloudBackupKDFParams())
		if err != nil {
			return "", nil, CloudBackupStatus{Error: "初始化云端加密仓库失败：" + err.Error()}
		}
		return cfg.RepoID, mk, CloudBackupStatus{OK: true, CreatedNewVault: true}
	}
	if !backuprepo.IsValidSafeID(id) {
		return "", nil, CloudBackupStatus{Error: "请检查仓库 ID 或重新查找仓库"}
	}
	cfg, err := backuprepo.LoadVaultConfig(ctx, store, id)
	if errors.Is(err, backuprepo.ErrNotFound) {
		return "", nil, CloudBackupStatus{Error: "未找到该仓库，请核对前缀和仓库 ID，或留空查找仓库"}
	}
	if err != nil {
		return "", nil, CloudBackupStatus{Error: "读取云端仓库配置失败：" + err.Error()}
	}
	var mk []byte
	if recovery != "" {
		mk, err = backuprepo.UnlockWithRecoveryKey(cfg, recovery)
	} else {
		mk, err = backuprepo.UnlockWithPassphrase(cfg, passphrase)
	}
	if err != nil {
		return "", nil, CloudBackupStatus{Error: "解锁云端仓库失败，请检查恢复密码或离线恢复密钥"}
	}
	return id, mk, CloudBackupStatus{OK: true}
}
