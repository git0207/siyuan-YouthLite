// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package model

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/siyuan-note/siyuan/kernel/backuprepo"
	"github.com/siyuan-note/siyuan/kernel/util"
)

func resetCloudBackupTestState(t *testing.T) {
	t.Helper()
	if Conf == nil {
		Conf = &AppConf{Lang: "zh_CN"}
	}
	if util.Langs == nil {
		util.Langs = map[string]map[int]string{}
	}
	if util.Langs[Conf.Lang] == nil {
		util.Langs[Conf.Lang] = map[int]string{
			158: "walk %s",
			159: "files %d/%d",
			160: "upsert %d",
			161: "upsert %d/%d",
		}
	}
	cloudBackupMu.Lock()
	cloudBackupRunning = false
	cloudBackupProg = backuprepo.BackupProgress{}
	cloudBackupLastAt = 0
	cloudBackupLastErr = ""
	cloudBackupLastRes = nil
	cloudRestoreRunning = false
	cloudRestoreProg = backuprepo.RestoreProgress{}
	cloudRestoreLastAt = 0
	cloudRestoreLastErr = ""
	cloudRestoreLastRes = nil
	cloudBackupMu.Unlock()
}

func writeModelTestFile(t *testing.T, root, rel string, data []byte) {
	t.Helper()
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, data, 0644); err != nil {
		t.Fatal(err)
	}
}

func TestStep32Discover(t *testing.T) {
	store, err := backuprepo.NewLocalDirStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old, oldKDF := cloudBackupStoreFactory, cloudBackupKDFParams
	defer func() { cloudBackupStoreFactory, cloudBackupKDFParams = old, oldKDF }()
	cloudBackupStoreFactory = func(backuprepo.OSSConfig) (backuprepo.ObjectStore, error) { return store, nil }
	cloudBackupKDFParams = func() backuprepo.KDFParams {
		return backuprepo.KDFParams{Algorithm: "argon2id", Time: 1, MemoryKiB: 16384, Threads: 2}
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	req := CloudBackupConfigInput{Region: "cn-chengdu", Bucket: "demo-bucket", AccessKeyID: "example-access-id", AccessKeySecret: "example-access-secret", Passphrase: "LocalOnlyTest32!"}
	mobile := func() MobileCloudBackupConfigureResult {
		raw, _ := json.Marshal(req)
		var r MobileCloudBackupConfigureResult
		if err := json.Unmarshal([]byte(CloudBackupConfigureMobile(string(raw))), &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	a := mobile()
	if !a.OK || !a.CreatedNewVault {
		t.Fatal(a.Error)
	}
	b := mobile()
	if !b.OK || b.RepoID != a.RepoID || b.CreatedNewVault {
		t.Fatalf("blank ID failed to reuse %s: %s %s", a.RepoID, b.RepoID, b.Error)
	}
	if backuprepo.LocalSecretProtectionSupported() {
		var st CloudBackupStatus
		if json.Unmarshal([]byte(CloudBackupConfigureDesktop(req)), &st) != nil || !st.OK || st.Config.RepoID != a.RepoID {
			t.Fatal("desktop discovery", st.Error)
		}
	}
	_, _, _, err = backuprepo.InitCloudVault(context.Background(), store, "repo-second", req.Passphrase, cloudBackupKDFParams())
	if err != nil {
		t.Fatal(err)
	}
	if mobile().OK {
		t.Fatal("ambiguous selection accepted")
	}
	if backuprepo.LocalSecretProtectionSupported() {
		var st CloudBackupStatus
		check := func(raw string, ok bool) {
			t.Helper()
			st = CloudBackupStatus{}
			if json.Unmarshal([]byte(raw), &st) != nil || st.OK != ok {
				t.Fatalf("unexpected status %s", raw)
			}
		}
		check(CloudBackupTestConnectionDesktop(req), true)
		if len(st.RepoIDs) != 2 {
			t.Fatal(st.RepoIDs)
		}
		check(CloudBackupConfigureDesktop(req), false)
		if len(st.RepoIDs) != 2 {
			t.Fatal(st.RepoIDs)
		}
		bad := req
		bad.RepoID = "repo-second"
		bad.Passphrase = "invalid-passphrase"
		check(CloudBackupConfigureDesktop(bad), false)
		check(CloudBackupStatusDesktop(), true)
		if st.Config.RepoID != a.RepoID {
			t.Fatal("lost previous binding")
		}
		bad.Passphrase = req.Passphrase
		check(CloudBackupConfigureDesktop(bad), true)
		if st.Config.RepoID != bad.RepoID {
			t.Fatal("switch failed")
		}
	}
	req.RepoID = "repo-second"
	if r := mobile(); !r.OK || r.CreatedNewVault || r.RepoID != req.RepoID {
		t.Fatal(r.Error)
	}
}

func TestStep32Switch(t *testing.T) {
	resetCloudBackupTestState(t)
	store, err := backuprepo.NewLocalDirStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	writeModelTestFile(t, filepath.Join(ws, "data"), "assets/test.txt", []byte("test"))
	writeModelTestFile(t, filepath.Join(ws, "data"), "assets/keep.txt", []byte("keep"))
	opts := OSSSyncOptions{Store: store, RepoID: "repo-first", MasterKey: make([]byte, 32), DeviceID: "win-32", DeviceName: "PC", DeviceOS: "windows", WorkspaceDir: ws, SkipLiveRefresh: true}
	for _, id := range []string{"repo-first", "repo-second", "repo-first"} {
		opts.RepoID = id
		if _, err := SyncOSSWorkspaceCore(context.Background(), opts); err != nil {
			t.Fatal(id, err)
		}
	}
	phone := opts
	phone.WorkspaceDir, phone.DeviceID, phone.DeviceOS = t.TempDir(), "android-32", "android"
	syncDevice := func(device OSSSyncOptions) {
		t.Helper()
		if _, err := SyncOSSWorkspaceCore(context.Background(), device); err != nil {
			t.Fatal(device.DeviceID, err)
		}
	}
	syncDevice(phone)
	file := filepath.Join(phone.WorkspaceDir, "data", "assets", "test.txt")
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(ws, "data", "assets", "test.txt")); err != nil {
		t.Fatal(err)
	}
	syncDevice(opts)
	syncDevice(phone)
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("deletion did not propagate after switching back")
	}
	if _, err := os.Stat(filepath.Join(phone.WorkspaceDir, "data", "assets", "keep.txt")); err != nil {
		t.Fatal(err)
	}
	opts.MasterKey[0] = 1
	if _, err := SyncOSSWorkspaceCore(context.Background(), opts); err == nil {
		t.Fatal("wrong key accepted")
	}
}
