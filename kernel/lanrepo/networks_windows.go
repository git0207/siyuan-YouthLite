// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package lanrepo

import (
	"net"
	"sort"
	"strings"

	"github.com/yusufpapurcu/wmi"
	"golang.org/x/sys/windows"
)

func adapterPriority(row *windows.MibIfRow2) int {
	// MIB_IF_ROW2 的 HardwareInterface 位用于区分实体网卡和虚拟以太网。
	const hardwareInterface = 1
	if row.InterfaceAndOperStatusFlags&hardwareInterface == 0 ||
		strings.Contains(strings.ToLower(windows.UTF16ToString(row.Description[:])), "tailscale") {
		return 0
	}
	switch row.Type {
	case windows.IF_TYPE_ETHERNET_CSMACD:
		return wiredPriority
	case windows.IF_TYPE_IEEE80211:
		return wifiPriority
	}
	return 0
}

// 仅使用 Windows 明确标为专用且处于活动状态的局域网，不推断公共 Wi-Fi 是否可信。
func PrivateNetworks() ([]Adapter, error) {
	var profiles []struct {
		InterfaceIndex  uint32
		NetworkCategory uint32
	}
	if err := wmi.QueryNamespace("SELECT InterfaceIndex, NetworkCategory FROM MSFT_NetConnectionProfile", &profiles, `ROOT\StandardCimv2`); err != nil {
		return nil, err
	}
	var result []Adapter
	for _, profile := range profiles {
		if profile.NetworkCategory != 1 {
			continue
		}
		iface, err := net.InterfaceByIndex(int(profile.InterfaceIndex))
		if err != nil || iface.Flags&net.FlagUp == 0 || iface.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addresses {
			ip, _, err := net.ParseCIDR(addr.String())
			if err == nil && ip.To4() != nil && ip.IsPrivate() {
				row := windows.MibIfRow2{InterfaceIndex: profile.InterfaceIndex}
				adapter := Adapter{Name: iface.Name, IP: ip.String()}
				if windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &row) == nil {
					adapter.Priority = adapterPriority(&row)
				}
				result = append(result, adapter)
				break
			}
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Priority != result[j].Priority {
			return result[i].Priority > result[j].Priority
		}
		return result[i].Name < result[j].Name
	})
	return result, nil
}
