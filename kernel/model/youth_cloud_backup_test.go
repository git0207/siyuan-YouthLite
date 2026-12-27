// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package model

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/siyuan-note/siyuan/kernel/backuprepo"
	"github.com/siyuan-note/siyuan/kernel/util"
)

func waitDesktopCloudBackupDone(t *testing.T, timeout time.Duration) CloudBackupStatus {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var st CloudBackupStatus
		if err := json.Unmarshal([]byte(CloudBackupStatusDesktop()), &st); err != nil {
			t.Fatal(err)
		}
		if !st.Running {
			return st
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("desktop cloud backup did not finish in time")
	return CloudBackupStatus{}
}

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

func waitDesktopCloudRestoreDone(t *testing.T, timeout time.Duration) CloudBackupStatus {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var st CloudBackupStatus
		if err := json.Unmarshal([]byte(CloudBackupStatusDesktop()), &st); err != nil {
			t.Fatal(err)
		}
		if !st.RestoreRunning {
			return st
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("desktop cloud restore did not finish in time")
	return CloudBackupStatus{}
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

func makeModelBlob(seed byte, size int) []byte {
	out := make([]byte, size)
	var x uint32 = 0x9e3779b9 ^ uint32(seed)*0x85ebca6b
	for i := range out {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		out[i] = byte(x)
	}
	return out
}

func TestStep27DesktopManualBackupMatrixAndResume(t *testing.T) {
	if !backuprepo.LocalSecretProtectionSupported() {
		t.Skip("Windows DPAPI desktop backup test requires Windows")
	}
	resetCloudBackupTestState(t)
	t.Cleanup(func() { resetCloudBackupTestState(t) })

	localAppData := t.TempDir()
	t.Setenv("LOCALAPPDATA", localAppData)

	ws := t.TempDir()
	dataDir := filepath.Join(ws, "data")
	prevWS, prevData := util.WorkspaceDir, util.DataDir
	util.WorkspaceDir, util.DataDir = ws, dataDir
	t.Cleanup(func() { util.WorkspaceDir, util.DataDir = prevWS, prevData })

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

	// 准备测试笔记、附件和账本
	nb := "20260101000000-nb00027"
	writeModelTestFile(t, dataDir, nb+"/.siyuan/conf.json", []byte(`{"name":"2026日记"}`))
	writeModelTestFile(t, dataDir, nb+"/20261227000001-note1.sy", []byte(`{"ID":"20261227000001-note1","Type":"NodeDocument","Properties":{"title":"初始日记"}}`))
	writeModelTestFile(t, dataDir, nb+"/20261227000002-note2.sy", []byte(`{"ID":"20261227000002-note2","Type":"NodeDocument","Properties":{"title":"待删日记"}}`))
	writeModelTestFile(t, dataDir, "assets/photo-init.png", makeModelBlob(7, 620*1024))
	writeModelTestFile(t, dataDir, "storage/av/20261227000003-av00027.json", []byte(`{"id":"20261227000003-av00027","name":"账本","rows":[{"id":"r1","amount":100.5}]}`))

	// 1. 测试连接与配置初始化
	secretAK := "dummy-step27-test-ak"
	secretSK := "dummy-step27-test-sk"
	testRaw := CloudBackupTestConnectionDesktop(CloudBackupConfigInput{
		Region:          "cn-chengdu",
		Endpoint:        "oss-cn-chengdu.aliyuncs.com",
		Bucket:          "demo-bucket",
		AccessKeyID:     secretAK,
		AccessKeySecret: secretSK,
	})
	var testSt CloudBackupStatus
	if err := json.Unmarshal([]byte(testRaw), &testSt); err != nil || !testSt.OK {
		t.Fatalf("test connection failed: %s", testRaw)
	}

	cfgRaw := CloudBackupConfigureDesktop(CloudBackupConfigInput{
		Region:          "cn-chengdu",
		Endpoint:        "oss-cn-chengdu.aliyuncs.com",
		Bucket:          "demo-bucket",
		AccessKeyID:     secretAK,
		AccessKeySecret: secretSK,
		Passphrase:      "DesktopPass#2026",
	})
	var cfgSt CloudBackupStatus
	if err := json.Unmarshal([]byte(cfgRaw), &cfgSt); err != nil || !cfgSt.OK || !cfgSt.VaultUnlocked || !cfgSt.CreatedNewVault {
		t.Fatalf("configure failed: %s", cfgRaw)
	}
	// 状态接口绝不能泄露 AK/SK/恢复密码
	statusRaw := CloudBackupStatusDesktop()
	for _, secret := range []string{secretAK, secretSK, "DesktopPass#2026"} {
		if strings.Contains(statusRaw, secret) {
			t.Fatalf("status JSON leaked secret %q: %s", secret, statusRaw)
		}
	}

	// 2. 导出离线恢复密钥（拒绝写入 data/ 目录，允许写到工作空间外，且不覆盖同名文件）
	badExportRaw := CloudBackupExportRecoveryKeyDesktop(filepath.Join(dataDir, "recovery.json"))
	if !strings.Contains(badExportRaw, "不能保存在笔记 data 目录内") {
		t.Fatalf("expected export inside data/ to be rejected, got %s", badExportRaw)
	}
	exportPath := filepath.Join(t.TempDir(), "backup-recovery-key.json")
	okExportRaw := CloudBackupExportRecoveryKeyDesktop(exportPath)
	if !strings.Contains(okExportRaw, `"ok":true`) {
		t.Fatalf("export recovery key failed: %s", okExportRaw)
	}
	dupExportRaw := CloudBackupExportRecoveryKeyDesktop(exportPath)
	if !strings.Contains(dupExportRaw, "目标文件已存在") {
		t.Fatalf("expected overwrite export to be rejected, got %s", dupExportRaw)
	}

	// 3. 对照场景一：首次完整备份
	_ = CloudBackupStartDesktop("首传", false, false)
	st1 := waitDesktopCloudBackupDone(t, 15*time.Second)
	if st1.LastError != "" || st1.LastResult == nil || st1.LastResult.Skipped || st1.LastResult.FileCount != 5 || st1.LastResult.UploadedFiles != 5 {
		t.Fatalf("initial backup unexpected status: %+v", st1)
	}
	t.Logf("MATRIX_1_INITIAL files=%d put_count=%d put_bytes=%d exists_count=%d",
		st1.LastResult.FileCount, st1.LastResult.RequestStats.PutCount, st1.LastResult.RequestStats.PutBytes, st1.LastResult.RequestStats.ExistsCount)

	// 4. 对照场景二：无修改 -> 跳过，零上传
	_ = CloudBackupStartDesktop("无修改", false, false)
	st2 := waitDesktopCloudBackupDone(t, 15*time.Second)
	if st2.LastCheckedAt <= st1.LastPublishedAt || st2.LastPublishedAt != st1.LastPublishedAt {
		t.Fatal("no-op must persist a new check time without advancing the published snapshot")
	}
	if st2.LastError != "" || st2.LastResult == nil || !st2.LastResult.Skipped || st2.LastResult.RequestStats.PutCount != 0 || st2.LastResult.RequestStats.PutBytes != 0 {
		t.Fatalf("no-op backup should skip with 0 puts: %+v", st2)
	}
	t.Logf("MATRIX_2_NOOP skipped=%v put_count=%d put_bytes=%d",
		st2.LastResult.Skipped, st2.LastResult.RequestStats.PutCount, st2.LastResult.RequestStats.PutBytes)

	// 5. 对照场景三：新增一张 580 KiB 照片 -> 仅上传新照片分块
	writeModelTestFile(t, dataDir, "assets/photo-added.png", makeModelBlob(9, 580*1024))
	_ = CloudBackupStartDesktop("新增照片", false, false)
	st3 := waitDesktopCloudBackupDone(t, 15*time.Second)
	if st3.LastError != "" || st3.LastResult == nil || st3.LastResult.UploadedFiles != 1 || st3.LastResult.DeduplicatedFiles != 5 {
		t.Fatalf("add photo backup unexpected result: %+v", st3)
	}
	t.Logf("MATRIX_3_ADD_PHOTO uploaded_files=%d uploaded_chunks=%d dedup_chunks=%d put_count=%d put_bytes=%d",
		st3.LastResult.UploadedFiles, st3.LastResult.UploadedChunks, st3.LastResult.DeduplicatedChunks, st3.LastResult.RequestStats.PutCount, st3.LastResult.RequestStats.PutBytes)

	// 6. 对照场景四：修改账目 -> 仅上传 1 个账本文件分块（极小字节）
	time.Sleep(20 * time.Millisecond)
	writeModelTestFile(t, dataDir, "storage/av/20261227000003-av00027.json", []byte(`{"id":"20261227000003-av00027","name":"账本","rows":[{"id":"r1","amount":100.5},{"id":"r2","amount":28.8}]}`))
	_ = CloudBackupStartDesktop("修改账目", true, false)
	st4 := waitDesktopCloudBackupDone(t, 15*time.Second)
	if st4.LastError != "" || st4.LastResult == nil || st4.LastResult.UploadedFiles != 1 || st4.LastResult.UploadedChunks != 1 || st4.LastResult.RequestStats.PutBytes > 8192 {
		t.Fatalf("edit ledger backup unexpected result: %+v", st4)
	}
	t.Logf("MATRIX_4_EDIT_LEDGER uploaded_files=%d uploaded_chunks=%d dedup_chunks=%d put_count=%d put_bytes=%d",
		st4.LastResult.UploadedFiles, st4.LastResult.UploadedChunks, st4.LastResult.DeduplicatedChunks, st4.LastResult.RequestStats.PutCount, st4.LastResult.RequestStats.PutBytes)

	// 7. 对照场景五：删除一篇笔记 -> 0 新增文件与分块，只发新索引和清单
	if err := os.Remove(filepath.Join(dataDir, filepath.FromSlash(nb+"/20261227000002-note2.sy"))); err != nil {
		t.Fatal(err)
	}
	_ = CloudBackupStartDesktop("删除笔记", false, false)
	st5 := waitDesktopCloudBackupDone(t, 15*time.Second)
	if st5.LastError != "" || st5.LastResult == nil || st5.LastResult.FileCount != 5 || st5.LastResult.UploadedFiles != 0 || st5.LastResult.UploadedChunks != 0 {
		t.Fatalf("delete note backup unexpected result: %+v", st5)
	}
	t.Logf("MATRIX_5_DELETE_NOTE files=%d uploaded_files=%d uploaded_chunks=%d put_count=%d put_bytes=%d",
		st5.LastResult.FileCount, st5.LastResult.UploadedFiles, st5.LastResult.UploadedChunks, st5.LastResult.RequestStats.PutCount, st5.LastResult.RequestStats.PutBytes)

	// 8. 对照场景六：失败后即使本地没有新变化，也能补传未发布快照
	writeModelTestFile(t, dataDir, "assets/photo-resume.png", makeModelBlob(13, 540*1024))
	var failCalls atomic.Int32
	simStore.BeforePut = func(key string, data []byte, opts backuprepo.PutOptions) error {
		if failCalls.Add(1) == 2 {
			return errors.New("simulated network break mid-upload")
		}
		return nil
	}
	_ = CloudBackupStartDesktop("中断续传测试", false, false)
	stFail := waitDesktopCloudBackupDone(t, 15*time.Second)
	simStore.BeforePut = nil
	if stFail.LastError == "" || !stFail.HasPending || stFail.PendingSnapshotID == "" {
		t.Fatalf("expected failed backup to preserve pending snapshot, got %+v", stFail)
	}

	// 不做任何本地文件改动，直接再次启动备份，应自动续传并清除 pending
	_ = CloudBackupStartDesktop("中断续传测试", false, false)
	stResume := waitDesktopCloudBackupDone(t, 15*time.Second)
	if stResume.LastError != "" || stResume.HasPending || stResume.LastResult == nil || !stResume.LastResult.ResumedPending || stResume.LastResult.Skipped {
		t.Fatalf("expected zero-change resume to succeed and clear pending, got %+v", stResume)
	}
	t.Logf("MATRIX_6_RESUME resumed=%v uploaded_files=%d uploaded_chunks=%d dedup_chunks=%d put_count=%d put_bytes=%d",
		stResume.LastResult.ResumedPending, stResume.LastResult.UploadedFiles, stResume.LastResult.UploadedChunks, stResume.LastResult.DeduplicatedChunks, stResume.LastResult.RequestStats.PutCount, stResume.LastResult.RequestStats.PutBytes)
}

func TestStep27LiveOSSDesktopBackupMatrix(t *testing.T) {
	if !backuprepo.LocalSecretProtectionSupported() {
		t.Skip("Windows DPAPI test requires Windows")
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
	runPrefix := fmt.Sprintf("%s/p27-%s-%s", strings.Trim(live.TestPrefix, "/"), time.Now().UTC().Format("20060102T150405Z"), hex.EncodeToString(randBuf))

	// 注册真实 OSS 清理器，保证跑完零残留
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
		t.Logf("LIVE_P27_CLEANUP prefix=%s deleted=%d remaining=%d", runPrefix, len(items), len(rem))
	})

	localAppData := t.TempDir()
	t.Setenv("LOCALAPPDATA", localAppData)
	ws := t.TempDir()
	dataDir := filepath.Join(ws, "data")
	prevWS, prevData := util.WorkspaceDir, util.DataDir
	util.WorkspaceDir, util.DataDir = ws, dataDir
	t.Cleanup(func() { util.WorkspaceDir, util.DataDir = prevWS, prevData })

	prevKDF := cloudBackupKDFParams
	cloudBackupKDFParams = func() backuprepo.KDFParams {
		return backuprepo.KDFParams{Algorithm: "argon2id", Time: 1, MemoryKiB: 16 * 1024, Threads: 2}
	}
	t.Cleanup(func() { cloudBackupKDFParams = prevKDF })

	nb := "20260101000000-nb27oss"
	writeModelTestFile(t, dataDir, nb+"/.siyuan/conf.json", []byte(`{"name":"2026真实OSS测试本"}`))
	writeModelTestFile(t, dataDir, nb+"/20261227000010-d1.sy", []byte(`{"ID":"20261227000010-d1","Type":"NodeDocument","Properties":{"title":"首篇日记"}}`))
	writeModelTestFile(t, dataDir, nb+"/20261227000011-d2.sy", []byte(`{"ID":"20261227000011-d2","Type":"NodeDocument","Properties":{"title":"将被删除的日记"}}`))
	writeModelTestFile(t, dataDir, "assets/init-photo.png", makeModelBlob(21, 560*1024))
	writeModelTestFile(t, dataDir, "storage/av/20261227000012-av27.json", []byte(`{"id":"20261227000012-av27","rows":[{"id":"r1","amt":50}]}`))

	cfgRaw := CloudBackupConfigureDesktop(CloudBackupConfigInput{
		Region:          live.Region,
		Endpoint:        live.Endpoint,
		Bucket:          live.Bucket,
		AccessKeyID:     live.AccessKeyID,
		AccessKeySecret: live.AccessKeySecret,
		KeyPrefix:       runPrefix,
		Passphrase:      "LiveP27Pass#2026",
	})
	var cfgSt CloudBackupStatus
	if err := json.Unmarshal([]byte(cfgRaw), &cfgSt); err != nil || !cfgSt.OK || !cfgSt.VaultUnlocked {
		t.Fatalf("live OSS configure failed: %s", cfgRaw)
	}

	// 1. 首传
	_ = CloudBackupStartDesktop("真实OSS首传", false, false)
	s1 := waitDesktopCloudBackupDone(t, 45*time.Second)
	if s1.LastError != "" || s1.LastResult == nil || s1.LastResult.Skipped {
		t.Fatalf("live OSS initial failed: %+v", s1)
	}
	t.Logf("LIVE_MATRIX_1_INIT files=%d uploaded_chunks=%d put_count=%d put_bytes=%d exists=%d",
		s1.LastResult.FileCount, s1.LastResult.UploadedChunks, s1.LastResult.RequestStats.PutCount, s1.LastResult.RequestStats.PutBytes, s1.LastResult.RequestStats.ExistsCount)

	// 2. 无修改
	_ = CloudBackupStartDesktop("真实OSS无修改", false, false)
	s2 := waitDesktopCloudBackupDone(t, 30*time.Second)
	if s2.LastError != "" || s2.LastResult == nil || !s2.LastResult.Skipped || s2.LastResult.RequestStats.PutCount != 0 {
		t.Fatalf("live OSS no-op failed: %+v", s2)
	}
	t.Logf("LIVE_MATRIX_2_NOOP skipped=%v put_count=%d put_bytes=%d",
		s2.LastResult.Skipped, s2.LastResult.RequestStats.PutCount, s2.LastResult.RequestStats.PutBytes)

	// 3. 新增照片
	writeModelTestFile(t, dataDir, "assets/new-photo.png", makeModelBlob(22, 540*1024))
	_ = CloudBackupStartDesktop("真实OSS新增照片", false, false)
	s3 := waitDesktopCloudBackupDone(t, 45*time.Second)
	if s3.LastError != "" || s3.LastResult == nil || s3.LastResult.UploadedFiles != 1 {
		t.Fatalf("live OSS add photo failed: %+v", s3)
	}
	t.Logf("LIVE_MATRIX_3_PHOTO uploaded_files=%d uploaded_chunks=%d dedup_chunks=%d put_count=%d put_bytes=%d",
		s3.LastResult.UploadedFiles, s3.LastResult.UploadedChunks, s3.LastResult.DeduplicatedChunks, s3.LastResult.RequestStats.PutCount, s3.LastResult.RequestStats.PutBytes)

	// 4. 修改账目
	time.Sleep(20 * time.Millisecond)
	writeModelTestFile(t, dataDir, "storage/av/20261227000012-av27.json", []byte(`{"id":"20261227000012-av27","rows":[{"id":"r1","amt":50},{"id":"r2","amt":18.5}]}`))
	_ = CloudBackupStartDesktop("真实OSS修改账目", true, false)
	s4 := waitDesktopCloudBackupDone(t, 45*time.Second)
	if s4.LastError != "" || s4.LastResult == nil || s4.LastResult.UploadedFiles != 1 || s4.LastResult.UploadedChunks != 1 {
		t.Fatalf("live OSS edit ledger failed: %+v", s4)
	}
	t.Logf("LIVE_MATRIX_4_LEDGER uploaded_files=%d uploaded_chunks=%d dedup_chunks=%d put_count=%d put_bytes=%d",
		s4.LastResult.UploadedFiles, s4.LastResult.UploadedChunks, s4.LastResult.DeduplicatedChunks, s4.LastResult.RequestStats.PutCount, s4.LastResult.RequestStats.PutBytes)

	// 5. 删除笔记
	if err := os.Remove(filepath.Join(dataDir, filepath.FromSlash(nb+"/20261227000011-d2.sy"))); err != nil {
		t.Fatal(err)
	}
	_ = CloudBackupStartDesktop("真实OSS删除笔记", false, false)
	s5 := waitDesktopCloudBackupDone(t, 45*time.Second)
	if s5.LastError != "" || s5.LastResult == nil || s5.LastResult.UploadedFiles != 0 || s5.LastResult.UploadedChunks != 0 {
		t.Fatalf("live OSS delete note failed: %+v", s5)
	}
	t.Logf("LIVE_MATRIX_5_DELETE files=%d uploaded_files=%d uploaded_chunks=%d put_count=%d put_bytes=%d",
		s5.LastResult.FileCount, s5.LastResult.UploadedFiles, s5.LastResult.UploadedChunks, s5.LastResult.RequestStats.PutCount, s5.LastResult.RequestStats.PutBytes)
}

func TestStep28DesktopHistoryMultiPointRestoreAndIsolationLift(t *testing.T) {
	if !backuprepo.LocalSecretProtectionSupported() {
		t.Skip("Windows DPAPI test requires Windows")
	}
	resetCloudBackupTestState(t)
	t.Cleanup(func() { resetCloudBackupTestState(t) })

	localAppData := t.TempDir()
	t.Setenv("LOCALAPPDATA", localAppData)

	wsFormal := t.TempDir()
	dataFormal := filepath.Join(wsFormal, "data")
	prevWS, prevData := util.WorkspaceDir, util.DataDir
	util.WorkspaceDir, util.DataDir = wsFormal, dataFormal
	t.Cleanup(func() { util.WorkspaceDir, util.DataDir = prevWS, prevData })

	cloudDir := t.TempDir()
	simStore, err := backuprepo.NewLocalDirStore(cloudDir)
	if err != nil {
		t.Fatal(err)
	}

	prevFactory := cloudBackupStoreFactory
	prevKDF := cloudBackupKDFParams
	prevDisk := cloudBackupDiskSpaceFn
	cloudBackupStoreFactory = func(cfg backuprepo.OSSConfig) (backuprepo.ObjectStore, error) {
		return simStore, nil
	}
	cloudBackupKDFParams = func() backuprepo.KDFParams {
		return backuprepo.KDFParams{Algorithm: "argon2id", Time: 1, MemoryKiB: 16 * 1024, Threads: 2}
	}
	t.Cleanup(func() {
		cloudBackupStoreFactory = prevFactory
		cloudBackupKDFParams = prevKDF
		cloudBackupDiskSpaceFn = prevDisk
	})

	nb := "20260101000000-nb00028"
	avPath := "storage/av/20261227000028-av00028.json"
	docPath := nb + "/20261227000028-diary.sy"
	writeModelTestFile(t, dataFormal, nb+"/.siyuan/conf.json", []byte(`{"name":"2026历史恢复测试本"}`))
	writeModelTestFile(t, dataFormal, docPath, []byte(`{"ID":"20261227000028-diary","Type":"NodeDocument","Properties":{"title":"版本1日记"}}`))
	writeModelTestFile(t, dataFormal, avPath, []byte(`{"id":"20261227000028-av00028","views":["table","calendar","kanban"],"rows":[{"id":"r1","amt":100.5}]}`))
	writeModelTestFile(t, dataFormal, "assets/pic1.png", makeModelBlob(28, 128*1024))

	cfgRaw := CloudBackupConfigureDesktop(CloudBackupConfigInput{
		Region:          "cn-chengdu",
		Endpoint:        "oss-cn-chengdu.aliyuncs.com",
		Bucket:          "demo-bucket",
		AccessKeyID:     "dummy-step28-test-ak",
		AccessKeySecret: "dummy-step28-test-sk",
		Passphrase:      "Step28RestorePass#2026",
	})
	var cfgSt CloudBackupStatus
	if err := json.Unmarshal([]byte(cfgRaw), &cfgSt); err != nil || !cfgSt.OK || !cfgSt.VaultUnlocked {
		t.Fatalf("configure failed: %s", cfgRaw)
	}

	// 时间点 T1：初始版本（账本 1 行 100.5）
	_ = CloudBackupStartDesktop("T1 初始版本", false, false)
	stT1 := waitDesktopCloudBackupDone(t, 15*time.Second)
	if stT1.LastError != "" || stT1.LastResult == nil {
		t.Fatalf("T1 backup failed: %+v", stT1)
	}
	snapT1 := stT1.LastResult.SnapshotID

	// 时间点 T2：修改日记 + 账本新增一行（合计 129.3）+ 新增图片
	time.Sleep(25 * time.Millisecond)
	writeModelTestFile(t, dataFormal, docPath, []byte(`{"ID":"20261227000028-diary","Type":"NodeDocument","Properties":{"title":"版本2修订日记"}}`))
	writeModelTestFile(t, dataFormal, avPath, []byte(`{"id":"20261227000028-av00028","views":["table","calendar","kanban"],"rows":[{"id":"r1","amt":100.5},{"id":"r2","amt":28.8}]}`))
	writeModelTestFile(t, dataFormal, "assets/pic2.png", makeModelBlob(29, 96*1024))
	_ = CloudBackupStartDesktop("T2 修订版本", true, false)
	stT2 := waitDesktopCloudBackupDone(t, 15*time.Second)
	if stT2.LastError != "" || stT2.LastResult == nil {
		t.Fatalf("T2 backup failed: %+v", stT2)
	}
	snapT2 := stT2.LastResult.SnapshotID

	// 同时写入一条模拟 Android 设备的历史快照，验证设备筛选功能
	cfgDir, _ := desktopCloudBackupConfigDir()
	loadedCfg, _ := backuprepo.LoadDesktopConfig(cfgDir)
	mk, _ := loadedCfg.MasterKeyBytes()
	wsAndroid := t.TempDir()
	writeModelTestFile(t, filepath.Join(wsAndroid, "data"), nb+"/20261227000029-android.sy", []byte(`{"ID":"20261227000029-android","Properties":{"title":"手机记录"}}`))
	androidEng, err := backuprepo.NewEngine(backuprepo.EngineOptions{
		WorkspaceDir: wsAndroid,
		RepoID:       cfgSt.Config.RepoID,
		DeviceID:     "android-p28",
		DeviceName:   "PixelTest",
		DeviceOS:     "android",
		MasterKey:    mk,
		Store:        simStore,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := androidEng.Backup(context.Background(), backuprepo.BackupOptions{Memo: "手机端测试快照", LastLANSyncAt: 1798290000000}); err != nil {
		t.Fatal(err)
	}

	// 1. 验证历史列表与筛选（all / current / android）
	var listAll, listCurrent, listAndroid CloudBackupSnapshotsResponse
	if err := json.Unmarshal([]byte(CloudBackupListSnapshotsDesktop("")), &listAll); err != nil || !listAll.OK || len(listAll.Snapshots) != 3 {
		t.Fatalf("list all snapshots failed: %+v err=%v", listAll, err)
	}
	if err := json.Unmarshal([]byte(CloudBackupListSnapshotsDesktop("current")), &listCurrent); err != nil || !listCurrent.OK || len(listCurrent.Snapshots) != 2 {
		t.Fatalf("list current device snapshots failed: %+v err=%v", listCurrent, err)
	}
	if err := json.Unmarshal([]byte(CloudBackupListSnapshotsDesktop("android")), &listAndroid); err != nil || !listAndroid.OK || len(listAndroid.Snapshots) != 1 || listAndroid.Snapshots[0].LastLANSyncAt != 1798290000000 {
		t.Fatalf("list android snapshots failed: %+v err=%v", listAndroid, err)
	}

	// 2. 验证禁止恢复到当前正式工作空间或其子目录
	curDevID, _, _ := currentBackupDeviceInfo()
	badOverlap := CloudBackupRestoreStartDesktop(CloudBackupRestoreInput{
		DeviceID:   curDevID,
		SnapshotID: snapT1,
		TargetDir:  filepath.Join(wsFormal, "sub-restore"),
	})
	if !strings.Contains(badOverlap, "禁止将历史备份恢复到当前工作空间") {
		t.Fatalf("expected overlapping target to be rejected: %s", badOverlap)
	}

	// 3. 验证磁盘空间不足时安全失败且原正式工作空间完好无损
	cloudBackupDiskSpaceFn = func(_ string) (uint64, error) { return 2 * 1024 * 1024, nil }
	lowDiskDir := filepath.Join(t.TempDir(), "low-disk-target")
	_ = CloudBackupRestoreStartDesktop(CloudBackupRestoreInput{
		DeviceID:   curDevID,
		SnapshotID: snapT2,
		TargetDir:  lowDiskDir,
	})
	stLow := waitDesktopCloudRestoreDone(t, 15*time.Second)
	cloudBackupDiskSpaceFn = nil
	if !strings.Contains(stLow.LastRestoreError, "可用空间不足") {
		t.Fatalf("expected insufficient disk space error, got %+v", stLow)
	}
	if _, statErr := os.Stat(lowDiskDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("low disk target should not exist: %v", statErr)
	}
	if raw, err := os.ReadFile(filepath.Join(dataFormal, filepath.FromSlash(docPath))); err != nil || !strings.Contains(string(raw), "版本2修订日记") {
		t.Fatalf("formal workspace was damaged after failed restore: %q %v", raw, err)
	}

	// 4. 清空原工作空间及本地 backup-repo 依赖，分别从 T1 和 T2 恢复到两个独立空目录并逐一核对内容与账本
	_ = os.RemoveAll(wsFormal)
	restoreT1Dir := filepath.Join(t.TempDir(), "restore-t1")
	_ = CloudBackupRestoreStartDesktop(CloudBackupRestoreInput{
		DeviceID:   curDevID,
		SnapshotID: snapT1,
		TargetDir:  restoreT1Dir,
	})
	resT1 := waitDesktopCloudRestoreDone(t, 15*time.Second)
	if resT1.LastRestoreError != "" || resT1.LastRestoreResult == nil || resT1.LastRestoreResult.RestoredFiles != 4 || !resT1.LastRestoreResult.LANIsolated {
		t.Fatalf("restore T1 failed: %+v", resT1)
	}
	if b, err := os.ReadFile(filepath.Join(restoreT1Dir, "data", filepath.FromSlash(docPath))); err != nil || !strings.Contains(string(b), "版本1日记") {
		t.Fatalf("T1 diary content mismatch: %q %v", b, err)
	}
	if _, statErr := os.Stat(filepath.Join(restoreT1Dir, "data", "assets", "pic2.png")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("T1 should not contain pic2.png added in T2")
	}

	restoreT2Dir := filepath.Join(t.TempDir(), "restore-t2")
	_ = CloudBackupRestoreStartDesktop(CloudBackupRestoreInput{
		DeviceID:   curDevID,
		SnapshotID: snapT2,
		TargetDir:  restoreT2Dir,
	})
	resT2 := waitDesktopCloudRestoreDone(t, 15*time.Second)
	if resT2.LastRestoreError != "" || resT2.LastRestoreResult == nil || resT2.LastRestoreResult.RestoredFiles != 5 || !resT2.LastRestoreResult.LANIsolated {
		t.Fatalf("restore T2 failed: %+v", resT2)
	}
	if b, err := os.ReadFile(filepath.Join(restoreT2Dir, "data", filepath.FromSlash(avPath))); err != nil || !strings.Contains(string(b), "28.8") {
		t.Fatalf("T2 ledger content mismatch: %q %v", b, err)
	}

	// 5. 切换当前工作空间到恢复副本 T2：验证内核自动隔离局域网同步，显式确认后成功解除隔离
	util.WorkspaceDir = restoreT2Dir
	util.DataDir = filepath.Join(restoreT2Dir, "data")
	var stIso CloudBackupStatus
	if err := json.Unmarshal([]byte(CloudBackupStatusDesktop()), &stIso); err != nil || !stIso.LANIsolated || stIso.LANIsolation == nil || stIso.LANIsolation.SourceSnapshotID != snapT2 {
		t.Fatalf("expected restored workspace status to report LAN isolation: %+v", stIso)
	}
	if got := CloudBackupClearLANIsolationDesktop(false); !strings.Contains(got, "必须明确确认") {
		t.Fatalf("expected unconfirmed isolation lift to be rejected: %s", got)
	}
	var stCleared CloudBackupStatus
	if err := json.Unmarshal([]byte(CloudBackupClearLANIsolationDesktop(true)), &stCleared); err != nil || !stCleared.OK || stCleared.LANIsolated {
		t.Fatalf("expected confirmed isolation lift to succeed: %+v", stCleared)
	}
}

func TestStep28LiveOSSMultiPointHistoryAndRestore(t *testing.T) {
	if !backuprepo.LocalSecretProtectionSupported() {
		t.Skip("Windows DPAPI test requires Windows")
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
	runPrefix := fmt.Sprintf("%s/p28-%s-%s", strings.Trim(live.TestPrefix, "/"), time.Now().UTC().Format("20060102T150405Z"), hex.EncodeToString(randBuf))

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
		t.Logf("LIVE_P28_CLEANUP prefix=%s deleted=%d remaining=%d", runPrefix, len(items), len(rem))
	})

	localAppData := t.TempDir()
	t.Setenv("LOCALAPPDATA", localAppData)
	wsOrigin := t.TempDir()
	dataOrigin := filepath.Join(wsOrigin, "data")
	prevWS, prevData := util.WorkspaceDir, util.DataDir
	util.WorkspaceDir, util.DataDir = wsOrigin, dataOrigin
	t.Cleanup(func() { util.WorkspaceDir, util.DataDir = prevWS, prevData })

	prevKDF := cloudBackupKDFParams
	cloudBackupKDFParams = func() backuprepo.KDFParams {
		return backuprepo.KDFParams{Algorithm: "argon2id", Time: 1, MemoryKiB: 16 * 1024, Threads: 2}
	}
	t.Cleanup(func() { cloudBackupKDFParams = prevKDF })

	nb := "20260101000000-nb28oss"
	docPath := nb + "/20261227000028-live.sy"
	avPath := "storage/av/20261227000028-avlive.json"
	writeModelTestFile(t, dataOrigin, nb+"/.siyuan/conf.json", []byte(`{"name":"2026真实OSS恢复验证本"}`))
	writeModelTestFile(t, dataOrigin, docPath, []byte(`{"ID":"20261227000028-live","Type":"NodeDocument","Properties":{"title":"真实OSS时间点1"}}`))
	writeModelTestFile(t, dataOrigin, avPath, []byte(`{"id":"20261227000028-avlive","rows":[{"id":"r1","amt":88.5}]}`))
	writeModelTestFile(t, dataOrigin, "assets/live-img.png", makeModelBlob(31, 200*1024))

	cfgRaw := CloudBackupConfigureDesktop(CloudBackupConfigInput{
		Region:          live.Region,
		Endpoint:        live.Endpoint,
		Bucket:          live.Bucket,
		AccessKeyID:     live.AccessKeyID,
		AccessKeySecret: live.AccessKeySecret,
		KeyPrefix:       runPrefix,
		Passphrase:      "LiveP28Pass#2026",
	})
	var cfgSt CloudBackupStatus
	if err := json.Unmarshal([]byte(cfgRaw), &cfgSt); err != nil || !cfgSt.OK || !cfgSt.VaultUnlocked {
		t.Fatalf("live OSS p28 configure failed: %s", cfgRaw)
	}

	_ = CloudBackupStartDesktop("真实OSS T1", false, false)
	s1 := waitDesktopCloudBackupDone(t, 45*time.Second)
	if s1.LastError != "" || s1.LastResult == nil {
		t.Fatalf("live OSS T1 failed: %+v", s1)
	}
	time.Sleep(25 * time.Millisecond)
	writeModelTestFile(t, dataOrigin, docPath, []byte(`{"ID":"20261227000028-live","Type":"NodeDocument","Properties":{"title":"真实OSS时间点2"}}`))
	writeModelTestFile(t, dataOrigin, avPath, []byte(`{"id":"20261227000028-avlive","rows":[{"id":"r1","amt":88.5},{"id":"r2","amt":11.5}]}`))
	_ = CloudBackupStartDesktop("真实OSS T2", true, false)
	s2 := waitDesktopCloudBackupDone(t, 45*time.Second)
	if s2.LastError != "" || s2.LastResult == nil {
		t.Fatalf("live OSS T2 failed: %+v", s2)
	}

	var listResp CloudBackupSnapshotsResponse
	if err := json.Unmarshal([]byte(CloudBackupListSnapshotsDesktop("")), &listResp); err != nil || !listResp.OK || len(listResp.Snapshots) != 2 {
		t.Fatalf("live OSS list snapshots failed: %+v err=%v", listResp, err)
	}
	t.Logf("LIVE_P28_LIST count=%d latest=%s older=%s", len(listResp.Snapshots), listResp.Snapshots[0].SnapshotID, listResp.Snapshots[1].SnapshotID)

	// 彻底移除原工作空间后，直接从真实阿里云 OSS 恢复 T1 和 T2 两个不同时间点
	_ = os.RemoveAll(wsOrigin)
	curDevID, _, _ := currentBackupDeviceInfo()
	t1Target := filepath.Join(t.TempDir(), "live-restore-t1")
	_ = CloudBackupRestoreStartDesktop(CloudBackupRestoreInput{DeviceID: curDevID, SnapshotID: s1.LastResult.SnapshotID, TargetDir: t1Target})
	r1 := waitDesktopCloudRestoreDone(t, 45*time.Second)
	if r1.LastRestoreError != "" || r1.LastRestoreResult == nil || !r1.LastRestoreResult.LANIsolated {
		t.Fatalf("live OSS restore T1 failed: %+v", r1)
	}
	if b, err := os.ReadFile(filepath.Join(t1Target, "data", filepath.FromSlash(docPath))); err != nil || !strings.Contains(string(b), "真实OSS时间点1") {
		t.Fatalf("live OSS T1 content mismatch: %q %v", b, err)
	}

	t2Target := filepath.Join(t.TempDir(), "live-restore-t2")
	_ = CloudBackupRestoreStartDesktop(CloudBackupRestoreInput{DeviceID: curDevID, SnapshotID: s2.LastResult.SnapshotID, TargetDir: t2Target})
	r2 := waitDesktopCloudRestoreDone(t, 45*time.Second)
	if r2.LastRestoreError != "" || r2.LastRestoreResult == nil || !r2.LastRestoreResult.LANIsolated {
		t.Fatalf("live OSS restore T2 failed: %+v", r2)
	}
	if b, err := os.ReadFile(filepath.Join(t2Target, "data", filepath.FromSlash(avPath))); err != nil || !strings.Contains(string(b), "11.5") {
		t.Fatalf("live OSS T2 ledger mismatch: %q %v", b, err)
	}
	t.Logf("LIVE_P28_RESTORE t1_files=%d t2_files=%d t2_bytes=%d", r1.LastRestoreResult.RestoredFiles, r2.LastRestoreResult.RestoredFiles, r2.LastRestoreResult.RestoredBytes)
}
