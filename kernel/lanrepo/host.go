// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package lanrepo

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	wifiPriority  = 1
	wiredPriority = 2
)

type Adapter struct {
	Name     string `json:"name"`
	IP       string `json:"ip"`
	Priority int    `json:"-"` // 0 只允许手选
}

type HostSettings struct {
	Adapter string `json:"adapter"`
	Auto    bool   `json:"auto"`
}

type HostStatus struct {
	HostSettings
	Enabled  bool      `json:"enabled"`
	Running  bool      `json:"running"`
	Address  string    `json:"address"`
	Networks []Adapter `json:"networks"`
	Error    string    `json:"error"`
}

// Host 仅管理本进程创建的服务，不接管其他进程的监听器。
type Host struct {
	mu        sync.Mutex
	dir, port string
	discover  func() ([]Adapter, error)
	state     HostStatus
	stop      context.CancelFunc
	done      chan error
	timer     *time.Timer
	closed    bool
}

func NewHost(dir, port string, discover func() ([]Adapter, error)) *Host {
	h := &Host{dir: dir, port: port, discover: discover}
	data, err := os.ReadFile(dir + ".service.json")
	var settings HostSettings
	if err == nil && json.Unmarshal(data, &settings) == nil {
		h.state.HostSettings = settings
		h.state.Enabled = settings.Auto
		if settings.Auto {
			h.timer = time.AfterFunc(0, h.refresh)
		}
	}
	return h
}

func (h *Host) refresh() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.state.Enabled && !h.closed {
		h.update()
	}
}

func (h *Host) halt() {
	if h.stop != nil {
		h.stop()
		<-h.done
		h.stop = nil
	}
	h.state.Address = ""
	h.state.Running = false
}

func (h *Host) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	if h.timer != nil {
		h.timer.Stop()
	}
	h.halt()
}

func (h *Host) Enabled() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.state.Enabled
}

// 仅暂停内置服务负责的本机配对，导入的远端配对和从未启用内置服务的旧工具不受影响。
func (h *Host) Paused(pair Pair) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.state.Running {
		return false
	}
	if _, err := os.Stat(h.dir + ".service.json"); err != nil {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(h.dir, "identity.json"))
	var id identity
	return err == nil && json.Unmarshal(raw, &id) == nil && id.Token == pair.Token
}

// Command 的 status 也用于用户在设置中重新检测刚接入的网络。
func (h *Host) Command(action, adapter string, auto bool) HostStatus {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return HostStatus{Error: "服务已退出"}
	}
	switch action {
	case "status":
	case "start", "restart", "stop":
		if action == "stop" {
			auto = false
			adapter = h.state.Adapter
		}
		settings := HostSettings{Adapter: adapter, Auto: auto}
		if os.MkdirAll(filepath.Dir(h.dir), 0700) != nil || save(h.dir+".service.json", settings) != nil {
			result := h.state
			result.Error = "无法保存服务设置"
			return result
		}
		h.state.HostSettings = settings
		h.state.Enabled = action != "stop"
		if action == "restart" || action == "stop" {
			h.halt()
		}
	default:
		return HostStatus{Error: "未知服务操作"}
	}
	h.update()
	return h.state
}

func (h *Host) update() {
	s := &h.state
	s.Error = ""
	networks, err := h.discover()
	s.Networks = networks
	if h.timer != nil {
		h.timer.Stop()
	}
	if !s.Enabled {
		return
	}
	defer func() { h.timer = time.AfterFunc(10*time.Second, h.refresh) }()
	if err != nil {
		h.halt()
		s.Error = "无法确认 Windows 网络类型，已暂停监听"
		return
	}
	var address string
	best := 0
	if s.Adapter == "" {
		for _, n := range networks {
			best = max(best, n.Priority)
		}
	}
	for _, n := range networks {
		if s.Adapter == "" {
			if best == 0 || n.Priority != best {
				continue
			}
		} else if n.Name != s.Adapter {
			continue
		}
		if address != "" {
			h.halt()
			s.Error = "检测到多个可用地址，请选择网卡"
			return
		}
		address = net.JoinHostPort(n.IP, h.port)
	}
	if address == "" {
		h.halt()
		s.Error = "等待可用的 Windows 专用网络，恢复连接后会自动重试"
		return
	}
	if h.stop != nil {
		select {
		case <-h.done:
			h.stop = nil
			s.Running = false
			s.Address = ""
		default:
			ip, _, _ := net.SplitHostPort(s.Address)
			if net.JoinHostPort(ip, h.port) == address {
				return
			}
		}
		h.halt()
	}
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan string, 1)
	done := make(chan error, 1)
	go func() { done <- serve(ctx, h.dir, address, func(addr string) { ready <- addr }) }()
	select {
	case s.Address = <-ready:
		h.stop = cancel
		h.done = done
		s.Running = true
	case err := <-done:
		cancel()
		var op *net.OpError
		switch {
		case errors.As(err, &op):
			s.Error = "无法监听 " + address + "，请检查端口占用或网卡状态"
		case err.Error() == "cannot lock LAN store":
			s.Error = "仓库正在使用，请关闭旧版同步工具或其他思源实例"
		case err.Error() == "choose an empty, dedicated LAN store":
			s.Error = "当前目录已有其他配对或文件，未覆盖原数据"
		default:
			s.Error = "服务启动失败：" + err.Error()
		}
	}
}
