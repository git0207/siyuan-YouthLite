// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package lanrepo

import (
	"net"
	"testing"

	"golang.org/x/sys/windows"
)

func TestAdapterPriority(t *testing.T) {
	row := windows.MibIfRow2{Type: windows.IF_TYPE_ETHERNET_CSMACD}
	if adapterPriority(&row) != 0 {
		t.Fatal("virtual ethernet")
	}
	row.InterfaceAndOperStatusFlags = 1
	if adapterPriority(&row) != wiredPriority {
		t.Fatal("wired")
	}
	row.Type = windows.IF_TYPE_IEEE80211
	if adapterPriority(&row) != wifiPriority {
		t.Fatal("wifi")
	}
	desc, _ := windows.UTF16FromString("Tailscale Tunnel")
	copy(row.Description[:], desc)
	if adapterPriority(&row) != 0 {
		t.Fatal("Tailscale")
	}
}

func TestPrivateNetworks(t *testing.T) {
	list, err := PrivateNetworks()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("private interfaces: %d", len(list))
	for _, a := range list {
		t.Logf("adapter %s, automatic priority %d", a.Name, a.Priority)
		ip := net.ParseIP(a.IP)
		if ip.To4() == nil || !ip.IsPrivate() || a.Name == "" {
			t.Fatal("invalid interface")
		}
	}
}
