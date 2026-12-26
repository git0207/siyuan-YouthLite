// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package model

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/siyuan-note/logging"
	"github.com/siyuan-note/siyuan/kernel/backuprepo"
	"github.com/siyuan-note/siyuan/kernel/lanrepo"
	"github.com/siyuan-note/siyuan/kernel/util"
)

var desktopHost *lanrepo.Host
var desktopHostMu sync.Mutex
var desktopNetworks func() ([]lanrepo.Adapter, error)

// InitDesktopLAN 在开始接收桌面请求前注册服务，首次使用不监听端口。
// 若当前工作空间来自云端恢复副本且仍处于局域网同步隔离状态，则不自动启动本机服务。
func InitDesktopLAN() {
	if desktopNetworks == nil || util.ReadOnly || !util.AttachUI || backuprepo.IsLANIsolated(util.WorkspaceDir) {
		return
	}
	if path, err := desktopLANPairPath(); err == nil {
		desktopHost = lanrepo.NewHost(filepath.Dir(path), "19420", desktopNetworks)
	}
}

func DesktopLANService(action, adapter string, auto bool) string {
	desktopHostMu.Lock()
	defer desktopHostMu.Unlock()
	if err := backuprepo.CheckLANAllowed(util.WorkspaceDir); err != nil {
		return desktopLANJSON(lanrepo.HostStatus{Error: err.Error()})
	}
	if desktopHost == nil {
		return desktopLANJSON(lanrepo.HostStatus{Error: "仅支持 Windows 桌面端"})
	}
	return desktopLANJSON(desktopHost.Command(action, adapter, auto))
}

// desktopLANPairPath 与 Windows 局域网同步工具的默认服务目录保持一致，让自动同步可以直接
// 使用手动工具已导入的配对文件。手机端配对文件仍保存在 Android 应用私有目录。
func desktopLANPairPath() (string, error) {
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cacheDir, "YouthLite", "LAN21", "pair.json"), nil
}

type desktopLANPairResult struct {
	OK       bool   `json:"ok"`
	Imported bool   `json:"imported"`
	Paused   bool   `json:"paused,omitempty"`
	Isolated bool   `json:"isolated,omitempty"`
	Address  string `json:"address,omitempty"`
	Error    string `json:"error,omitempty"`
}

type desktopLANResult struct {
	LANResult
	Error string `json:"Error,omitempty"`
}

func desktopLANJSON(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return `{"Error":"encode LAN sync result failed"}`
	}
	return string(data)
}

// LANPairStatusDesktop 返回桌面端默认配对文件的状态。它不把 Token 或仓库密钥交给界面。
func LANPairStatusDesktop() string {
	path, err := desktopLANPairPath()
	if err != nil {
		return desktopLANJSON(desktopLANPairResult{OK: false, Error: "读取配对状态失败"})
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return desktopLANJSON(desktopLANPairResult{OK: true, Imported: false})
	}
	if err != nil {
		logging.LogErrorf("desktop LAN read pair status failed: %s", err)
		return desktopLANJSON(desktopLANPairResult{OK: false, Error: "读取配对状态失败"})
	}
	pair, err := lanrepo.ParsePair(raw)
	if err != nil {
		logging.LogErrorf("desktop LAN invalid pair file [%s]: %s", path, err)
		return desktopLANJSON(desktopLANPairResult{OK: false, Error: "配对文件无效"})
	}
	isolated := backuprepo.IsLANIsolated(util.WorkspaceDir)
	return desktopLANJSON(desktopLANPairResult{OK: true, Imported: true, Address: pair.Address, Paused: isolated || (desktopHost != nil && desktopHost.Paused(pair)), Isolated: isolated})
}

// LANImportPairDesktop 校验并原子替换桌面端默认配对文件。用户也可以继续通过手动工具使用它的路径。
func LANImportPairDesktop(content string) string {
	desktopHostMu.Lock()
	defer desktopHostMu.Unlock()
	if desktopHost != nil && desktopHost.Enabled() {
		return desktopLANJSON(desktopLANPairResult{Error: "请先停止本机同步服务再导入其他配对"})
	}
	pair, err := lanrepo.ParsePair([]byte(content))
	if err != nil {
		return desktopLANJSON(desktopLANPairResult{OK: false, Error: "配对文件无效"})
	}
	path, err := desktopLANPairPath()
	if err != nil {
		return desktopLANJSON(desktopLANPairResult{OK: false, Error: "无法定位配对文件目录"})
	}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		logging.LogErrorf("desktop LAN create pair directory failed: %s", err)
		return desktopLANJSON(desktopLANPairResult{OK: false, Error: "无法保存配对文件"})
	}
	tmp, err := os.CreateTemp(dir, ".pair-*.tmp")
	if err != nil {
		logging.LogErrorf("desktop LAN create pair temp file failed: %s", err)
		return desktopLANJSON(desktopLANPairResult{OK: false, Error: "无法保存配对文件"})
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err = tmp.WriteString(content); err == nil {
		err = tmp.Close()
	} else {
		_ = tmp.Close()
	}
	if err == nil {
		err = os.Chmod(tmpPath, 0600)
	}
	if err == nil {
		err = os.Rename(tmpPath, path)
	}
	if err != nil {
		logging.LogErrorf("desktop LAN save pair file failed: %s", err)
		return desktopLANJSON(desktopLANPairResult{OK: false, Error: "无法保存配对文件"})
	}
	return desktopLANJSON(desktopLANPairResult{OK: true, Address: pair.Address})
}

// LANSyncWorkspaceDesktop 在正在运行的桌面内核内执行一次局域网同步，返回与手机端一致的 JSON。
func LANSyncWorkspaceDesktop(decisionsJSON string) string {
	var decisions []string
	if decisionsJSON != "" {
		if err := json.Unmarshal([]byte(decisionsJSON), &decisions); err != nil {
			return `{"Error":"invalid LAN decisions JSON"}`
		}
	}
	path, err := desktopLANPairPath()
	if err != nil {
		return desktopLANJSON(desktopLANResult{Error: "无法定位配对文件"})
	}
	if _, err = os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return desktopLANJSON(desktopLANResult{Error: "尚未导入配对文件"})
	}
	result, err := SyncLANWorkspaceInProcess(path, decisions)
	out := desktopLANResult{LANResult: result}
	if err != nil {
		logging.LogErrorf("desktop LAN sync failed: %s", err)
		out.Error = err.Error()
	}
	return desktopLANJSON(out)
}

// LANReadRecoveryDesktop 返回冲突账本的 base/local/remote 三份备份供界面逐字段对比。
func LANReadRecoveryDesktop(ticket string) string {
	if len(ticket) != 64 {
		return `{"Error":"invalid LAN conflict ticket"}`
	}
	if _, err := hex.DecodeString(ticket); err != nil {
		return `{"Error":"invalid LAN conflict ticket"}`
	}
	root := filepath.Join(util.WorkspaceDir, "lan-repo", "recovery", ticket)
	out := map[string]any{}
	for _, name := range []string{"base", "local", "remote"} {
		raw, err := os.ReadFile(filepath.Join(root, name+".json"))
		if err != nil {
			return `{"Error":"read LAN conflict backup failed"}`
		}
		var doc any
		if err = json.Unmarshal(raw, &doc); err != nil {
			return `{"Error":"decode LAN conflict backup failed"}`
		}
		out[name] = doc
	}
	data, err := json.Marshal(out)
	if err != nil {
		return `{"Error":"encode LAN conflict backup failed"}`
	}
	return string(data)
}
