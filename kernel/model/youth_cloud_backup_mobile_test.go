// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package model

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/siyuan-note/siyuan/kernel/backuprepo"
	"github.com/siyuan-note/siyuan/kernel/util"
)

func waitMobileBackupDone(t *testing.T, publicCfgJSON string, timeout time.Duration) CloudBackupStatus {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var st CloudBackupStatus
		if err := json.Unmarshal([]byte(CloudBackupStatusMobile(publicCfgJSON)), &st); err != nil {
			t.Fatal(err)
		}
		if !st.Running {
			return st
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("mobile cloud backup did not finish in time")
	return CloudBackupStatus{}
}

func waitMobileRestoreDone(t *testing.T, publicCfgJSON string, timeout time.Duration) CloudBackupStatus {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var st CloudBackupStatus
		if err := json.Unmarshal([]byte(CloudBackupStatusMobile(publicCfgJSON)), &st); err != nil {
			t.Fatal(err)
		}
		if !st.RestoreRunning {
			return st
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("mobile cloud restore did not finish in time")
	return CloudBackupStatus{}
}

func TestStep29CrossDeviceWindowsAndAndroidBackupRestore(t *testing.T) {
	if !backuprepo.LocalSecretProtectionSupported() {
		t.Skip("Windows DPAPI desktop side requires Windows")
	}
	resetCloudBackupTestState(t)
	t.Cleanup(func() { resetCloudBackupTestState(t) })

	localAppData := t.TempDir()
	t.Setenv("LOCALAPPDATA", localAppData)

	cloudDir := t.TempDir()
	simStore, err := backuprepo.NewLocalDirStore(cloudDir)
	if err != nil {
		t.Fatal(err)
	}
	prevFactory := cloudBackupStoreFactory
	prevKDF := cloudBackupKDFParams
	cloudBackupStoreFactory = func(cfg backuprepo.OSSConfig) (backuprepo.ObjectStore, error) {
		return simStore, nil
	}
	cloudBackupKDFParams = func() backuprepo.KDFParams {
		return backuprepo.KDFParams{Algorithm: "argon2id", Time: 1, MemoryKiB: 16 * 1024, Threads: 2}
	}
	t.Cleanup(func() {
		cloudBackupStoreFactory = prevFactory
		cloudBackupKDFParams = prevKDF
	})

	prevWS, prevData := util.WorkspaceDir, util.DataDir
	t.Cleanup(func() { util.WorkspaceDir, util.DataDir = prevWS, prevData })

	sharedPhoto := makeModelBlob(29, 550*1024)
	nb := "20260101000000-nb29x"
	avPath := "storage/av/20261227000029-av29.json"

	// 1. Windows 端初始化加密仓库并上传电脑笔记、550 KiB 大图和账本
	wsWin := t.TempDir()
	util.WorkspaceDir = wsWin
	util.DataDir = filepath.Join(wsWin, "data")
	writeModelTestFile(t, util.DataDir, nb+"/.siyuan/conf.json", []byte(`{"name":"2026双端交叉测试本"}`))
	writeModelTestFile(t, util.DataDir, nb+"/20261227000001-win.sy", []byte(`{"ID":"20261227000001-win","Properties":{"title":"电脑笔记"}}`))
	writeModelTestFile(t, util.DataDir, avPath, []byte(`{"id":"20261227000029-av29","rows":[{"id":"r1","amt":199.9}]}`))
	writeModelTestFile(t, util.DataDir, "assets/shared-29.png", sharedPhoto)

	passphrase := "CrossDevice29Pass#2026"
	cfgRaw := CloudBackupConfigureDesktop(CloudBackupConfigInput{
		Region:          "cn-chengdu",
		Endpoint:        "oss-cn-chengdu.aliyuncs.com",
		Bucket:          "demo-bucket",
		AccessKeyID:     "dummy-cross29-test-ak",
		AccessKeySecret: "dummy-cross29-test-sk",
		Passphrase:      passphrase,
	})
	var winCfgSt CloudBackupStatus
	if err := json.Unmarshal([]byte(cfgRaw), &winCfgSt); err != nil || !winCfgSt.OK || !winCfgSt.VaultUnlocked {
		t.Fatalf("Windows configure failed: %s", cfgRaw)
	}
	repoID := winCfgSt.Config.RepoID

	_ = CloudBackupStartDesktop("Windows 首传", false, false)
	winRes := waitDesktopCloudBackupDone(t, 15*time.Second)
	if winRes.LastError != "" || winRes.LastResult == nil {
		t.Fatalf("Windows backup failed: %+v", winRes)
	}
	winSnapID := winRes.LastResult.SnapshotID
	winDevID := winRes.CurrentDeviceID

	// 2. Android 端使用同一 RepoID 与恢复密码经 mobile 桥解锁仓库
	wsAndroid := t.TempDir()
	util.WorkspaceDir = wsAndroid
	util.DataDir = filepath.Join(wsAndroid, "data")
	writeModelTestFile(t, util.DataDir, "assets/shared-29.png", sharedPhoto)
	writeModelTestFile(t, util.DataDir, nb+"/20261227000002-android.sy", []byte(`{"ID":"20261227000002-android","Properties":{"title":"手机端独立笔记"}}`))

	mobileCfgReq, _ := json.Marshal(MobileCloudBackupConfig{
		Region:          "cn-chengdu",
		Endpoint:        "oss-cn-chengdu.aliyuncs.com",
		Bucket:          "demo-bucket",
		AccessKeyID:     "dummy-cross29-test-ak",
		AccessKeySecret: "dummy-cross29-test-sk",
		RepoID:          repoID,
		Passphrase:      passphrase,
		DeviceID:        "android-pixel-29",
		DeviceName:      "Pixel-29",
		DeviceOS:        "android",
	})
	var mCfgRes MobileCloudBackupConfigureResult
	if err := json.Unmarshal([]byte(CloudBackupConfigureMobile(string(mobileCfgReq))), &mCfgRes); err != nil || !mCfgRes.OK || mCfgRes.MasterKeyBase64 == "" {
		t.Fatalf("Android configure/unlock failed: %+v err=%v", mCfgRes, err)
	}
	if recKey := CloudBackupFormatRecoveryKeyMobile(repoID, mCfgRes.MasterKeyBase64); !strings.Contains(recKey, repoID) {
		t.Fatalf("CloudBackupFormatRecoveryKeyMobile failed: %q", recKey)
	}

	mobileRuntimeCfg, _ := json.Marshal(MobileCloudBackupConfig{
		Region:          "cn-chengdu",
		Endpoint:        "oss-cn-chengdu.aliyuncs.com",
		Bucket:          "demo-bucket",
		AccessKeyID:     "dummy-cross29-test-ak",
		AccessKeySecret: "dummy-cross29-test-sk",
		RepoID:          repoID,
		MasterKeyBase64: mCfgRes.MasterKeyBase64,
		DeviceID:        "android-pixel-29",
		DeviceName:      "Pixel-29",
		DeviceOS:        "android",
	})
	mobilePubCfg, _ := json.Marshal(backuprepo.DesktopPublicConfig{
		Region:         "cn-chengdu",
		Endpoint:       "oss-cn-chengdu.aliyuncs.com",
		Bucket:         "demo-bucket",
		RepoID:         repoID,
		HasCredentials: true,
		VaultUnlocked:  true,
	})

	// 3. Android 端异步增量备份（共享 550 KiB 图片被去重，只上传 1 篇手机笔记分块）
	simStore.ResetStats()
	startRaw := CloudBackupStartMobile(string(mobileRuntimeCfg), "Android 独立备份", false, false)
	if !strings.Contains(startRaw, `"running":true`) {
		t.Fatalf("expected mobile start to return immediately with running=true: %s", startRaw)
	}
	androidRes := waitMobileBackupDone(t, string(mobilePubCfg), 15*time.Second)
	if androidRes.LastCheckedAt == 0 || androidRes.LastCheckedAt != androidRes.LastPublishedAt {
		t.Fatal("published snapshot must also complete the daily check")
	}
	if androidRes.LastError != "" || androidRes.LastResult == nil || androidRes.LastResult.UploadedChunks != 1 || androidRes.LastResult.DeduplicatedChunks < 1 {
		t.Fatalf("Android incremental dedup backup unexpected: %+v", androidRes)
	}
	androidSnapID := androidRes.LastResult.SnapshotID
	t.Logf("STEP29_ANDROID_BACKUP uploaded_chunks=%d dedup_chunks=%d put_bytes=%d",
		androidRes.LastResult.UploadedChunks, androidRes.LastResult.DeduplicatedChunks, simStore.Stats().PutBytes)

	// 4. 手机端查看全部历史，包含 Windows + Android 两台设备互不覆盖的快照
	var snapList CloudBackupSnapshotsResponse
	if err := json.Unmarshal([]byte(CloudBackupListSnapshotsMobile(string(mobileRuntimeCfg), "all")), &snapList); err != nil || !snapList.OK || len(snapList.Snapshots) != 2 {
		t.Fatalf("mobile list snapshots expected 2 devices, got %+v err=%v", snapList, err)
	}

	// Both transports must operate on the same encrypted policy and snapshot graph.
	save, _ := json.Marshal(backuprepo.RetentionRequest{Action: "save", RepoID: repoID, Days: 30, Count: 4})
	var management struct {
		OK     bool
		Report backuprepo.RetentionReport
	}
	if err := json.Unmarshal([]byte(CloudRetentionDesktop(string(save))), &management); err != nil || !management.OK {
		t.Fatal("desktop save policy", err, management)
	}
	inspect, _ := json.Marshal(backuprepo.RetentionRequest{Action: "inspect", RepoID: repoID})
	management.OK = false
	if err := json.Unmarshal([]byte(CloudRetentionMobile(string(mobileRuntimeCfg), string(inspect))), &management); err != nil || !management.OK || management.Report.Count != 4 || management.Report.Days != 30 || management.Report.Snapshots != 2 || management.Report.HistoryBytes != 0 || management.Report.Bytes <= 0 {
		t.Fatal("mobile read policy", err, management)
	}

	// 5. 交叉恢复一：手机恢复电脑快照到独立空目录，并验证重启后仍保持 同步隔离
	androidRestoredWinDir := filepath.Join(t.TempDir(), "restored-win-on-android")
	_ = CloudBackupRestoreStartMobile(string(mobileRuntimeCfg), winDevID, winSnapID, androidRestoredWinDir, "", "")
	mRestoreRes := waitMobileRestoreDone(t, string(mobilePubCfg), 15*time.Second)
	if mRestoreRes.LastRestoreError != "" || mRestoreRes.LastRestoreResult == nil || mRestoreRes.LastRestoreResult.RestoredFiles != 4 {
		t.Fatalf("Android restore Windows snapshot failed: %+v", mRestoreRes)
	}
	if b, err := os.ReadFile(filepath.Join(androidRestoredWinDir, "data", filepath.FromSlash(avPath))); err != nil || !strings.Contains(string(b), "199.9") {
		t.Fatalf("Android restored Windows ledger mismatch: %q %v", b, err)
	}
	// 模拟手机重启打开恢复后的工作空间，内核持久读取 lan-isolation.json
	resetCloudBackupTestState(t)
	util.WorkspaceDir = androidRestoredWinDir
	util.DataDir = filepath.Join(androidRestoredWinDir, "data")
	if !backuprepo.IsLANIsolated(util.WorkspaceDir) {
		t.Fatal("expected Android restored workspace to remain LAN-isolated after restart")
	}

	// 6. 交叉恢复二：电脑恢复手机快照到独立空目录
	util.WorkspaceDir = wsWin
	util.DataDir = filepath.Join(wsWin, "data")
	winRestoredAndroidDir := filepath.Join(t.TempDir(), "restored-android-on-win")
	_ = CloudBackupRestoreStartDesktop(CloudBackupRestoreInput{
		DeviceID:   "android-pixel-29",
		SnapshotID: androidSnapID,
		TargetDir:  winRestoredAndroidDir,
	})
	wRestoreRes := waitDesktopCloudRestoreDone(t, 15*time.Second)
	if wRestoreRes.LastRestoreError != "" || wRestoreRes.LastRestoreResult == nil || wRestoreRes.LastRestoreResult.RestoredFiles != 2 {
		t.Fatalf("Windows restore Android snapshot failed: %+v", wRestoreRes)
	}
	if b, err := os.ReadFile(filepath.Join(winRestoredAndroidDir, "data", "assets", "shared-29.png")); err != nil || !bytes.Equal(b, sharedPhoto) {
		t.Fatalf("Windows restored Android shared photo mismatch: err=%v", err)
	}
	if !backuprepo.IsLANIsolated(winRestoredAndroidDir) {
		t.Fatal("expected Windows restored Android workspace to be LAN-isolated")
	}
}

func TestStep29LiveOSSCrossDeviceWindowsAndAndroid(t *testing.T) {
	if !backuprepo.LocalSecretProtectionSupported() {
		t.Skip("Windows DPAPI desktop side requires Windows")
	}
	cfgPath, err := filepath.Abs(filepath.Join("..", "..", "..", ".dev", "oss-test.local.json"))
	if err != nil {
		t.Skip("cannot locate .dev/oss-test.local.json")
	}
	raw, err := os.ReadFile(cfgPath)
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("live OSS config not present")
	}
	if err != nil {
		t.Fatal(err)
	}
	var live struct {
		Region          string `json:"region"`
		Endpoint        string `json:"endpoint"`
		Bucket          string `json:"bucket"`
		AccessKeyID     string `json:"accessKeyId"`
		AccessKeySecret string `json:"accessKeySecret"`
		TestPrefix      string `json:"testPrefix"`
	}
	if err := json.Unmarshal(raw, &live); err != nil {
		t.Fatal(err)
	}
	if live.Region == "" || live.Bucket == "" || live.AccessKeyID == "" || live.AccessKeySecret == "" {
		t.Skip("incomplete live OSS config")
	}
	if live.TestPrefix == "" {
		live.TestPrefix = "youthlite-backup-test"
	}

	resetCloudBackupTestState(t)
	t.Cleanup(func() { resetCloudBackupTestState(t) })

	randBuf := make([]byte, 4)
	_, _ = rand.Read(randBuf)
	runPrefix := fmt.Sprintf("%s/p29-%s-%s", strings.Trim(live.TestPrefix, "/"), time.Now().UTC().Format("20060102T150405Z"), hex.EncodeToString(randBuf))

	cleanStore, err := backuprepo.NewOSSStore(backuprepo.OSSConfig{
		Region:          live.Region,
		Endpoint:        live.Endpoint,
		Bucket:          live.Bucket,
		AccessKeyID:     live.AccessKeyID,
		AccessKeySecret: live.AccessKeySecret,
		KeyPrefix:       runPrefix,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		items, _ := cleanStore.List(ctx, "")
		for _, item := range items {
			_ = cleanStore.Delete(ctx, item.Key)
		}
		rem, _ := cleanStore.List(ctx, "")
		t.Logf("LIVE_P29_CLEANUP prefix=%s deleted=%d remaining=%d", runPrefix, len(items), len(rem))
	})

	localAppData := t.TempDir()
	t.Setenv("LOCALAPPDATA", localAppData)
	prevWS, prevData := util.WorkspaceDir, util.DataDir
	t.Cleanup(func() { util.WorkspaceDir, util.DataDir = prevWS, prevData })

	prevKDF := cloudBackupKDFParams
	cloudBackupKDFParams = func() backuprepo.KDFParams {
		return backuprepo.KDFParams{Algorithm: "argon2id", Time: 1, MemoryKiB: 16 * 1024, Threads: 2}
	}
	t.Cleanup(func() { cloudBackupKDFParams = prevKDF })

	sharedPhoto := makeModelBlob(33, 300*1024)
	nb := "20260101000000-nb29oss"

	// 1. Windows 端上传真实 OSS
	wsWin := t.TempDir()
	util.WorkspaceDir = wsWin
	util.DataDir = filepath.Join(wsWin, "data")
	writeModelTestFile(t, util.DataDir, nb+"/.siyuan/conf.json", []byte(`{"name":"2026真实OSS双端交叉本"}`))
	writeModelTestFile(t, util.DataDir, nb+"/20261227000001-win.sy", []byte(`{"ID":"20261227000001-win","Properties":{"title":"真实OSS电脑笔记"}}`))
	writeModelTestFile(t, util.DataDir, "assets/shared-live-29.png", sharedPhoto)

	passphrase := "LiveCross29#2026"
	var winCfg CloudBackupStatus
	_ = json.Unmarshal([]byte(CloudBackupConfigureDesktop(CloudBackupConfigInput{
		Region:          live.Region,
		Endpoint:        live.Endpoint,
		Bucket:          live.Bucket,
		AccessKeyID:     live.AccessKeyID,
		AccessKeySecret: live.AccessKeySecret,
		KeyPrefix:       runPrefix,
		Passphrase:      passphrase,
	})), &winCfg)
	if !winCfg.OK || !winCfg.VaultUnlocked {
		t.Fatalf("live Windows configure failed: %+v", winCfg)
	}
	_ = CloudBackupStartDesktop("真实OSS电脑快照", false, false)
	winSt := waitDesktopCloudBackupDone(t, 45*time.Second)
	if winSt.LastError != "" || winSt.LastResult == nil {
		t.Fatalf("live Windows backup failed: %+v", winSt)
	}

	// 2. Android 端解锁同一仓库并上传共享大图 + 手机笔记
	wsAndroid := t.TempDir()
	util.WorkspaceDir = wsAndroid
	util.DataDir = filepath.Join(wsAndroid, "data")
	writeModelTestFile(t, util.DataDir, "assets/shared-live-29.png", sharedPhoto)
	writeModelTestFile(t, util.DataDir, nb+"/20261227000002-android.sy", []byte(`{"ID":"20261227000002-android","Properties":{"title":"真实OSS手机笔记"}}`))

	mCfgReq, _ := json.Marshal(MobileCloudBackupConfig{
		Region:          live.Region,
		Endpoint:        live.Endpoint,
		Bucket:          live.Bucket,
		AccessKeyID:     live.AccessKeyID,
		AccessKeySecret: live.AccessKeySecret,
		KeyPrefix:       runPrefix,
		RepoID:          winCfg.Config.RepoID,
		Passphrase:      passphrase,
		DeviceID:        "android-live-29",
		DeviceName:      "AndroidLive29",
		DeviceOS:        "android",
	})
	var mCfg MobileCloudBackupConfigureResult
	if err := json.Unmarshal([]byte(CloudBackupConfigureMobile(string(mCfgReq))), &mCfg); err != nil || !mCfg.OK {
		t.Fatalf("live Android unlock failed: %+v err=%v", mCfg, err)
	}
	mRunCfg, _ := json.Marshal(MobileCloudBackupConfig{
		Region:          live.Region,
		Endpoint:        live.Endpoint,
		Bucket:          live.Bucket,
		AccessKeyID:     live.AccessKeyID,
		AccessKeySecret: live.AccessKeySecret,
		KeyPrefix:       runPrefix,
		RepoID:          winCfg.Config.RepoID,
		MasterKeyBase64: mCfg.MasterKeyBase64,
		DeviceID:        "android-live-29",
		DeviceName:      "AndroidLive29",
		DeviceOS:        "android",
	})
	mPubCfg, _ := json.Marshal(backuprepo.DesktopPublicConfig{
		Region:         live.Region,
		Endpoint:       live.Endpoint,
		Bucket:         live.Bucket,
		KeyPrefix:      runPrefix,
		RepoID:         winCfg.Config.RepoID,
		HasCredentials: true,
		VaultUnlocked:  true,
	})
	_ = CloudBackupStartMobile(string(mRunCfg), "真实OSS手机快照", false, false)
	andSt := waitMobileBackupDone(t, string(mPubCfg), 45*time.Second)
	if andSt.LastError != "" || andSt.LastResult == nil || andSt.LastResult.UploadedChunks != 1 {
		t.Fatalf("live Android backup failed: %+v", andSt)
	}
	t.Logf("LIVE_P29_ANDROID_DEDUP uploaded_chunks=%d dedup_chunks=%d put_bytes=%d",
		andSt.LastResult.UploadedChunks, andSt.LastResult.DeduplicatedChunks, andSt.LastResult.RequestStats.PutBytes)

	// 3. 手机恢复电脑快照 + 电脑恢复手机快照
	andTarget := filepath.Join(t.TempDir(), "live-and-restores-win")
	_ = CloudBackupRestoreStartMobile(string(mRunCfg), winSt.CurrentDeviceID, winSt.LastResult.SnapshotID, andTarget, "", "")
	rA := waitMobileRestoreDone(t, string(mPubCfg), 45*time.Second)
	if rA.LastRestoreError != "" || rA.LastRestoreResult == nil || !rA.LastRestoreResult.LANIsolated {
		t.Fatalf("live Android restore Windows snapshot failed: %+v", rA)
	}

	util.WorkspaceDir = wsWin
	util.DataDir = filepath.Join(wsWin, "data")
	winTarget := filepath.Join(t.TempDir(), "live-win-restores-and")
	_ = CloudBackupRestoreStartDesktop(CloudBackupRestoreInput{
		DeviceID:   "android-live-29",
		SnapshotID: andSt.LastResult.SnapshotID,
		TargetDir:  winTarget,
	})
	rW := waitDesktopCloudRestoreDone(t, 45*time.Second)
	if rW.LastRestoreError != "" || rW.LastRestoreResult == nil || !rW.LastRestoreResult.LANIsolated {
		t.Fatalf("live Windows restore Android snapshot failed: %+v", rW)
	}
	if b, err := os.ReadFile(filepath.Join(winTarget, "data", nb, "20261227000002-android.sy")); err != nil || !strings.Contains(string(b), "真实OSS手机笔记") {
		t.Fatalf("live Windows restored Android doc mismatch: %q %v", b, err)
	}
}

func TestStep29ConcurrentDualDeviceUploadNoHistoryOverwrite(t *testing.T) {
	cloudDir := t.TempDir()
	store, err := backuprepo.NewLocalDirStore(cloudDir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	kdf := backuprepo.KDFParams{Algorithm: "argon2id", Time: 1, MemoryKiB: 16 * 1024, Threads: 2}
	repoID, err := backuprepo.NewRepoID()
	if err != nil {
		t.Fatal(err)
	}
	_, masterKey, _, err := backuprepo.InitCloudVault(ctx, store, repoID, "DualUpload29#Pass", kdf)
	if err != nil {
		t.Fatal(err)
	}

	sharedAsset := makeModelBlob(77, 420*1024)
	nb := "20260101000000-nb29conc"

	wsWin := t.TempDir()
	writeModelTestFile(t, filepath.Join(wsWin, "data"), nb+"/.siyuan/conf.json", []byte(`{"name":"并发测试本"}`))
	writeModelTestFile(t, filepath.Join(wsWin, "data"), nb+"/20261227000010-win.sy", []byte(`{"ID":"20261227000010-win","Properties":{"title":"电脑并发写入"}}`))
	writeModelTestFile(t, filepath.Join(wsWin, "data"), "assets/common-77.png", sharedAsset)

	wsAnd := t.TempDir()
	writeModelTestFile(t, filepath.Join(wsAnd, "data"), nb+"/.siyuan/conf.json", []byte(`{"name":"并发测试本"}`))
	writeModelTestFile(t, filepath.Join(wsAnd, "data"), nb+"/20261227000011-and.sy", []byte(`{"ID":"20261227000011-and","Properties":{"title":"手机并发写入"}}`))
	writeModelTestFile(t, filepath.Join(wsAnd, "data"), "assets/common-77.png", sharedAsset)

	winEng, err := backuprepo.NewEngine(backuprepo.EngineOptions{
		WorkspaceDir: wsWin,
		RepoID:       repoID,
		DeviceID:     "win-conc-1",
		DeviceName:   "WinPC",
		DeviceOS:     "windows",
		MasterKey:    masterKey,
		Store:        store,
	})
	if err != nil {
		t.Fatal(err)
	}
	andEng, err := backuprepo.NewEngine(backuprepo.EngineOptions{
		WorkspaceDir: wsAnd,
		RepoID:       repoID,
		DeviceID:     "and-conc-1",
		DeviceName:   "AndroidPhone",
		DeviceOS:     "android",
		MasterKey:    masterKey,
		Store:        store,
	})
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	var winRes, andRes *backuprepo.BackupResult
	var winErr, andErr error

	wg.Add(2)
	go func() {
		defer wg.Done()
		winRes, winErr = winEng.Backup(ctx, backuprepo.BackupOptions{Memo: "并发上传-Windows", Force: true})
	}()
	go func() {
		defer wg.Done()
		andRes, andErr = andEng.Backup(ctx, backuprepo.BackupOptions{Memo: "并发上传-Android", Force: true})
	}()
	wg.Wait()

	if winErr != nil || winRes == nil || winRes.Manifest == nil {
		t.Fatalf("concurrent Windows backup failed: res=%+v err=%v", winRes, winErr)
	}
	if andErr != nil || andRes == nil || andRes.Manifest == nil {
		t.Fatalf("concurrent Android backup failed: res=%+v err=%v", andRes, andErr)
	}

	// 双端各自历史完整保留，互不覆盖
	snaps, err := backuprepo.ListSnapshots(ctx, store, repoID, masterKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != 2 {
		t.Fatalf("expected 2 independent device snapshots, got %d: %+v", len(snaps), snaps)
	}
	seen := map[string]string{}
	for _, s := range snaps {
		seen[s.DeviceID] = s.SnapshotID
	}
	if seen["win-conc-1"] != winRes.Manifest.SnapshotID || seen["and-conc-1"] != andRes.Manifest.SnapshotID {
		t.Fatalf("snapshot history mismatch after concurrent upload: seen=%v", seen)
	}

	// 验证两份快照均可完整恢复出各自数据
	winRestoreDir := filepath.Join(t.TempDir(), "r-win")
	if _, err := backuprepo.RestoreWorkspace(ctx, backuprepo.RestoreOptions{
		Store:              store,
		RepoID:             repoID,
		TargetWorkspaceDir: winRestoreDir,
		DeviceID:           "win-conc-1",
		SnapshotID:         winRes.Manifest.SnapshotID,
		MasterKey:          masterKey,
	}); err != nil {
		t.Fatalf("restore win concurrent snapshot failed: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(winRestoreDir, "data", nb, "20261227000010-win.sy")); err != nil || !strings.Contains(string(b), "电脑并发写入") {
		t.Fatalf("win restored doc mismatch: %q %v", b, err)
	}

	andRestoreDir := filepath.Join(t.TempDir(), "r-and")
	if _, err := backuprepo.RestoreWorkspace(ctx, backuprepo.RestoreOptions{
		Store:              store,
		RepoID:             repoID,
		TargetWorkspaceDir: andRestoreDir,
		DeviceID:           "and-conc-1",
		SnapshotID:         andRes.Manifest.SnapshotID,
		MasterKey:          masterKey,
	}); err != nil {
		t.Fatalf("restore android concurrent snapshot failed: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(andRestoreDir, "data", nb, "20261227000011-and.sy")); err != nil || !strings.Contains(string(b), "手机并发写入") {
		t.Fatalf("android restored doc mismatch: %q %v", b, err)
	}
}
