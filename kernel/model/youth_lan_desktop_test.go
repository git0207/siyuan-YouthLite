// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package model

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/siyuan-note/siyuan/kernel/backuprepo"
	"github.com/siyuan-note/siyuan/kernel/lanrepo"
	"github.com/siyuan-note/siyuan/kernel/util"
)

func desktopTestPair(t *testing.T, address string) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(time.Hour),
	}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(lanrepo.Pair{
		Address: address, Certificate: cert, Token: strings.Repeat("t", 32), Key: bytes.Repeat([]byte{1}, 32),
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func desktopJSONField(t *testing.T, raw, name string) any {
	t.Helper()
	got := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	return got[name]
}

func TestDesktopLANPairImportAndStatus(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LOCALAPPDATA", home)
	path, err := desktopLANPairPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, "YouthLite", "LAN21", "pair.json"); path != want {
		t.Fatalf("unexpected desktop pair path %s, want %s", path, want)
	}
	if status := LANPairStatusDesktop(); desktopJSONField(t, status, "ok") != true || desktopJSONField(t, status, "imported") != false {
		t.Fatalf("unexpected missing pair status: %s", status)
	}
	if got := LANImportPairDesktop(`{"Address":""}`); desktopJSONField(t, got, "ok") != false {
		t.Fatalf("accepted invalid pair: %s", got)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("invalid pair should not create a file: %v", err)
	}
	pair := desktopTestPair(t, "127.0.0.1:19420")
	if got := LANImportPairDesktop(pair); desktopJSONField(t, got, "ok") != true || desktopJSONField(t, got, "address") != "127.0.0.1:19420" {
		t.Fatalf("unexpected import result: %s", got)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != pair {
		t.Fatalf("saved pair differs: %v", err)
	}
	if status := LANPairStatusDesktop(); desktopJSONField(t, status, "ok") != true ||
		desktopJSONField(t, status, "imported") != true || desktopJSONField(t, status, "address") != "127.0.0.1:19420" {
		t.Fatalf("unexpected imported pair status: %s", status)
	}
	if status := LANPairStatusDesktop(); strings.Contains(status, strings.Repeat("t", 32)) {
		t.Fatalf("pair status leaked the token: %s", status)
	}
	if got := LANImportPairDesktop(desktopTestPair(t, "8.8.8.8:19420")); desktopJSONField(t, got, "ok") != false {
		t.Fatalf("accepted non-private pair address: %s", got)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != pair {
		t.Fatalf("invalid replacement damaged the existing pair: %v", err)
	}
}

func TestDesktopLANMethodsRejectInvalidInput(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LOCALAPPDATA", home)
	if got := LANSyncWorkspaceDesktop("not json"); got != `{"Error":"invalid LAN decisions JSON"}` {
		t.Fatalf("unexpected invalid decisions result: %s", got)
	}
	if got := LANSyncWorkspaceDesktop(""); !strings.Contains(got, "尚未导入配对文件") {
		t.Fatalf("unexpected missing pair sync result: %s", got)
	}
	if got := LANReadRecoveryDesktop("../../etc"); !strings.Contains(got, "invalid LAN conflict ticket") {
		t.Fatalf("unexpected invalid ticket result: %s", got)
	}
	if got := LANReadRecoveryDesktop(strings.Repeat("a", 64)); !strings.Contains(got, "read LAN conflict backup failed") {
		t.Fatalf("unexpected missing recovery result: %s", got)
	}
}

func TestDesktopLANBlockedWhenWorkspaceRestoreIsolated(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LOCALAPPDATA", home)
	ws := t.TempDir()
	prevWS := util.WorkspaceDir
	util.WorkspaceDir = ws
	t.Cleanup(func() { util.WorkspaceDir = prevWS })

	pair := desktopTestPair(t, "127.0.0.1:19420")
	if got := LANImportPairDesktop(pair); desktopJSONField(t, got, "ok") != true {
		t.Fatalf("import pair failed: %s", got)
	}
	if err := backuprepo.MarkLANIsolated(ws, backuprepo.LANIsolationState{
		SourceRepoID:     "repo-test",
		SourceDeviceID:   "win-a",
		SourceSnapshotID: "snap-1",
		SourceIndexID:    strings.Repeat("a", 40),
	}); err != nil {
		t.Fatal(err)
	}

	status := LANPairStatusDesktop()
	if desktopJSONField(t, status, "paused") != true || desktopJSONField(t, status, "isolated") != true {
		t.Fatalf("expected isolated pair status to be paused+isolated: %s", status)
	}
	if got := LANSyncWorkspaceDesktop(""); !strings.Contains(got, "云端恢复副本") {
		t.Fatalf("expected restored workspace sync to be rejected: %s", got)
	}
	if got := DesktopLANService("start", "", true); !strings.Contains(got, "云端恢复副本") {
		t.Fatalf("expected restored workspace host start to be rejected: %s", got)
	}
}
