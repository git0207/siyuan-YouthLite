// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package lanrepo

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAutomaticWiredPreference(t *testing.T) {
	wifi := Adapter{Name: "WLAN", IP: "127.0.0.1", Priority: wifiPriority}
	lan := Adapter{Name: "LAN", IP: "127.0.0.2", Priority: wiredPriority}
	tunnel := Adapter{Name: "Tailscale", IP: "127.0.0.3"}
	networks := []Adapter{tunnel, wifi, lan}
	h := NewHost(filepath.Join(t.TempDir(), "LAN21"), "0", func() ([]Adapter, error) { return networks, nil })
	defer h.Close()
	check := func(adapter, ip string) {
		t.Helper()
		s := h.Command("start", adapter, false)
		if ip == "" {
			if s.Running {
				t.Fatal(s)
			}
			return
		}
		if !s.Running || !strings.HasPrefix(s.Address, ip+":") {
			t.Fatal(s)
		}
	}
	check("", lan.IP)
	check(wifi.Name, wifi.IP)
	networks = []Adapter{tunnel, wifi}
	check("", wifi.IP)
	networks = []Adapter{tunnel}
	check("", "")
	networks = []Adapter{lan, wifi, tunnel}
	check("", lan.IP)
	networks = append(networks, Adapter{Name: "LAN2", IP: "127.0.0.4", Priority: wiredPriority})
	check("", "")
}

func TestEmbeddedLANHost(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "LAN21")
	var networks []Adapter
	makeHost := func() *Host { return NewHost(dir, "0", func() ([]Adapter, error) { return networks, nil }) }
	h := makeHost()
	defer h.Close()
	if s := h.Command("status", "", false); s.Enabled || s.Running {
		t.Fatal(s)
	}
	if s := h.Command("start", "", true); !s.Enabled || s.Running {
		t.Fatal(s)
	}
	networks = []Adapter{{"one", "127.0.0.1", wiredPriority}, {"two", "127.0.0.2", wiredPriority}}
	if s := h.Command("status", "", false); s.Running {
		t.Fatal("ambiguous network")
	}
	s := h.Command("start", "one", true)
	if !s.Running || s.Error != "" {
		t.Fatal(s)
	}
	pair := func() Pair {
		b, e := os.ReadFile(filepath.Join(dir, "pair.json"))
		if e != nil {
			t.Fatal(e)
		}
		p, e := ParsePair(b)
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	old := pair()
	if s = h.Command("start", "one", true); s.Address != old.Address {
		t.Fatal(s)
	}
	if e := Serve(dir, "127.0.0.1:0", func(string) { t.Fatal("duplicate listener") }); e == nil {
		t.Fatal("missing lock")
	}
	networks = networks[1:]
	if s = h.Command("status", "", false); s.Running {
		t.Fatal("unexpected fallback")
	}
	if c, e := net.DialTimeout("tcp", old.Address, time.Second); e == nil {
		c.Close()
		t.Fatal("still listening")
	}
	networks = []Adapter{{"one", "127.0.0.2", wiredPriority}}
	if s = h.Command("status", "", false); !s.Running || !strings.HasPrefix(s.Address, "127.0.0.2:") {
		t.Fatal(s)
	}
	if s = h.Command("restart", "one", true); !s.Running || pair().Token != old.Token {
		t.Fatal(s)
	}
	h.Close()
	next := makeHost()
	defer next.Close()
	if s = next.Command("status", "", false); !s.Running || s.Adapter != "one" || pair().Token != old.Token {
		t.Fatal(s)
	}
	next.Command("stop", "", false)
	last := makeHost()
	defer last.Close()
	if s = last.Command("status", "", false); s.Running || s.Auto {
		t.Fatal(s)
	}
}

func TestEmbeddedPortBusy(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	h := NewHost(filepath.Join(t.TempDir(), "LAN21"), port, func() ([]Adapter, error) { return []Adapter{{"one", "127.0.0.1", wiredPriority}}, nil })
	defer h.Close()
	if s := h.Command("start", "one", false); s.Running || !strings.Contains(s.Error, "端口") {
		t.Fatal(s)
	}
	ln.Close()
	if s := h.Command("status", "", false); !s.Running {
		t.Fatal(s)
	}
}

func TestPairOnlyStoreIsPreserved(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "pair.json")
	if err := os.WriteFile(name, []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	h := NewHost(dir, "0", func() ([]Adapter, error) { return []Adapter{{"one", "127.0.0.1", wiredPriority}}, nil })
	defer h.Close()
	if s := h.Command("start", "one", true); s.Running || s.Error == "" {
		t.Fatal(s)
	}
	if data, _ := os.ReadFile(name); string(data) != "other" {
		t.Fatal("pair overwritten")
	}
}
