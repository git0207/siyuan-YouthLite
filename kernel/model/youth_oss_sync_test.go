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
	"sync/atomic"
	"testing"
	"time"

	"github.com/siyuan-note/siyuan/kernel/backuprepo"
)

type noDeleteSyncStore struct {
	backuprepo.ObjectStore
	deleteCalls atomic.Int32
}

func (s *noDeleteSyncStore) Delete(ctx context.Context, key string) error {
	s.deleteCalls.Add(1)
	return fmt.Errorf("%w: DeleteObject forbidden on production prefix", backuprepo.ErrAccessDenied)
}

func makeStep30LedgerJSON(rows []struct {
	ID   string
	Name string
	Amt  string
}) []byte {
	blockVals := make([]map[string]any, 0, len(rows))
	amtVals := make([]map[string]any, 0, len(rows))
	itemIDs := make([]string, 0, len(rows))
	for _, r := range rows {
		itemIDs = append(itemIDs, r.ID)
		blockVals = append(blockVals, map[string]any{
			"id":      "v-blk-" + r.ID,
			"keyID":   "col-block",
			"blockID": r.ID,
			"type":    "block",
			"block":   map[string]any{"id": r.ID, "content": r.Name},
		})
		amtVals = append(amtVals, map[string]any{
			"id":      "v-amt-" + r.ID,
			"keyID":   "col-amt",
			"blockID": r.ID,
			"type":    "number",
			"number":  map[string]any{"content": r.Amt, "isNotEmpty": true},
		})
	}
	doc := map[string]any{
		"id":   "20261227000030-av30",
		"spec": 2,
		"name": "2026年度账本",
		"keyValues": []map[string]any{
			{"key": map[string]any{"id": "col-block", "name": "内容", "type": "block"}, "values": blockVals},
			{"key": map[string]any{"id": "col-amt", "name": "金额", "type": "number"}, "values": amtVals},
		},
		"views": []map[string]any{
			{"id": "view-table", "name": "表格", "type": "table", "itemIds": itemIDs},
		},
	}
	raw, _ := json.Marshal(doc)
	return raw
}

func TestStep30OSSBidirectionalSyncLedgerMergeConflictAndConcurrency(t *testing.T) {
	resetCloudBackupTestState(t)
	t.Cleanup(func() { resetCloudBackupTestState(t) })
	rawStore, err := backuprepo.NewLocalDirStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := &noDeleteSyncStore{ObjectStore: rawStore}
	masterKey := make([]byte, backuprepo.MasterKeySize)
	if _, err := rand.Read(masterKey); err != nil {
		t.Fatal(err)
	}
	repoID := "repo-oss-sync-30"
	ctx := context.Background()

	wsWin := t.TempDir()
	wsAnd := t.TempDir()
	nb := "20260101000000-nb30"
	avRel := "storage/av/20261227000030-av30.json"
	photo := makeModelBlob(30, 180*1024)

	// 1. 电脑端初始化笔记、180 KiB 图片与 2 条账目，首次同步到 OSS
	writeModelTestFile(t, filepath.Join(wsWin, "data"), nb+"/.siyuan/conf.json", []byte(`{"name":"2026双向同步本"}`))
	writeModelTestFile(t, filepath.Join(wsWin, "data"), nb+"/20261227000001-base.sy", []byte(`{"ID":"20261227000001-base","Properties":{"title":"初始笔记"}}`))
	writeModelTestFile(t, filepath.Join(wsWin, "data"), "assets/photo-30.png", photo)
	baseRows := []struct{ ID, Name, Amt string }{
		{"r1", "早餐", "15"},
		{"r2", "地铁", "6"},
	}
	writeModelTestFile(t, filepath.Join(wsWin, "data"), avRel, makeStep30LedgerJSON(baseRows))

	winOpts := OSSSyncOptions{
		Store: store, RepoID: repoID, MasterKey: masterKey,
		DeviceID: "win-30", DeviceName: "WinPC", DeviceOS: "windows",
		WorkspaceDir: wsWin, SkipLiveRefresh: true,
	}
	andOpts := OSSSyncOptions{
		Store: store, RepoID: repoID, MasterKey: masterKey,
		DeviceID: "and-30", DeviceName: "AndroidPhone", DeviceOS: "android",
		WorkspaceDir: wsAnd, SkipLiveRefresh: true,
	}

	r1, err := SyncOSSWorkspaceCore(ctx, winOpts)
	if err != nil || r1.HeadSeq != 1 {
		t.Fatalf("Win initial sync failed: res=%+v err=%v", r1, err)
	}

	// 2. 手机端首次拉取，完整获得笔记、原图与账本
	r2, err := SyncOSSWorkspaceCore(ctx, andOpts)
	if err != nil || r2.Upserts < 4 {
		t.Fatalf("Android initial pull failed: res=%+v err=%v", r2, err)
	}
	if b, err := os.ReadFile(filepath.Join(wsAnd, "data", "assets", "photo-30.png")); err != nil || !bytes.Equal(b, photo) {
		t.Fatalf("Android pulled photo mismatch: err=%v", err)
	}

	// 3. 双端离线同时新增不同账目与不同笔记：自动按行合并，零覆盖
	winRows := append(append([]struct{ ID, Name, Amt string }{}, baseRows...), struct{ ID, Name, Amt string }{"r3", "电脑午餐", "38"})
	andRows := append(append([]struct{ ID, Name, Amt string }{}, baseRows...), struct{ ID, Name, Amt string }{"r4", "手机咖啡", "22"})
	writeModelTestFile(t, filepath.Join(wsWin, "data"), avRel, makeStep30LedgerJSON(winRows))
	writeModelTestFile(t, filepath.Join(wsWin, "data"), nb+"/20261227000002-win.sy", []byte(`{"ID":"20261227000002-win","Properties":{"title":"电脑新增"}}`))
	writeModelTestFile(t, filepath.Join(wsAnd, "data"), avRel, makeStep30LedgerJSON(andRows))
	writeModelTestFile(t, filepath.Join(wsAnd, "data"), nb+"/20261227000003-and.sy", []byte(`{"ID":"20261227000003-and","Properties":{"title":"手机新增"}}`))

	if _, err := SyncOSSWorkspaceCore(ctx, winOpts); err != nil {
		t.Fatalf("Win push r3 failed: %v", err)
	}
	rMerge, err := SyncOSSWorkspaceCore(ctx, andOpts)
	if err != nil || len(rMerge.Blocked) != 0 || len(rMerge.Merged) != 1 {
		t.Fatalf("Android row-level auto merge failed: res=%+v err=%v", rMerge, err)
	}
	if _, err := SyncOSSWorkspaceCore(ctx, winOpts); err != nil {
		t.Fatalf("Win pull merged ledger failed: %v", err)
	}
	for label, ws := range map[string]string{"win": wsWin, "and": wsAnd} {
		rawAV, err := os.ReadFile(filepath.Join(ws, "data", filepath.FromSlash(avRel)))
		if err != nil || !strings.Contains(string(rawAV), "电脑午餐") || !strings.Contains(string(rawAV), "手机咖啡") {
			t.Fatalf("%s ledger missing merged rows: %q err=%v", label, rawAV, err)
		}
		if _, err := os.Stat(filepath.Join(ws, "data", nb, "20261227000002-win.sy")); err != nil {
			t.Fatalf("%s missing win doc: %v", label, err)
		}
		if _, err := os.Stat(filepath.Join(ws, "data", nb, "20261227000003-and.sy")); err != nil {
			t.Fatalf("%s missing and doc: %v", label, err)
		}
	}

	// 4. 双端同时修改同一行 r1：自动暂停保存三版本备份，用户裁决后成功提交（保持合并后的行顺序 r1,r2,r4,r3，避免触发双端同时重排保护）
	winConfRows := []struct{ ID, Name, Amt string }{{"r1", "早餐", "111"}, {"r2", "地铁", "6"}, {"r4", "手机咖啡", "22"}, {"r3", "电脑午餐", "38"}}
	andConfRows := []struct{ ID, Name, Amt string }{{"r1", "早餐", "222"}, {"r2", "地铁", "6"}, {"r4", "手机咖啡", "22"}, {"r3", "电脑午餐", "38"}}
	writeModelTestFile(t, filepath.Join(wsWin, "data"), avRel, makeStep30LedgerJSON(winConfRows))
	writeModelTestFile(t, filepath.Join(wsAnd, "data"), avRel, makeStep30LedgerJSON(andConfRows))

	if _, err := SyncOSSWorkspaceCore(ctx, winOpts); err != nil {
		t.Fatalf("Win push conflict r1 failed: %v", err)
	}
	rBlocked, err := SyncOSSWorkspaceCore(ctx, andOpts)
	if err != nil || len(rBlocked.Blocked) != 1 || rBlocked.Blocked[0].Ticket == "" {
		t.Fatalf("expected Android same-row conflict pause, got res=%+v err=%v", rBlocked, err)
	}
	ticket := rBlocked.Blocked[0].Ticket
	recJSON := ReadOSSSyncRecovery(wsAnd, ticket)
	if !strings.Contains(recJSON, `"111"`) || !strings.Contains(recJSON, `"222"`) || !strings.Contains(recJSON, `"15"`) {
		t.Fatalf("unexpected 3-version recovery JSON: %s", recJSON)
	}

	andResolve := andOpts
	andResolve.Decisions = []string{"local:" + ticket}
	if rDone, err := SyncOSSWorkspaceCore(ctx, andResolve); err != nil || len(rDone.Blocked) != 0 {
		t.Fatalf("Android conflict resolution failed: res=%+v err=%v", rDone, err)
	}
	if _, err := SyncOSSWorkspaceCore(ctx, winOpts); err != nil {
		t.Fatalf("Win pull resolved conflict failed: %v", err)
	}
	if rawWin, err := os.ReadFile(filepath.Join(wsWin, "data", filepath.FromSlash(avRel))); err != nil || !strings.Contains(string(rawWin), `"222"`) {
		t.Fatalf("Win did not receive resolved r1=222: %q err=%v", rawWin, err)
	}

	// 5. 双端真并发提交：CAS 冲突自动重试合并，两篇新文档全部收敛不丢失
	writeModelTestFile(t, filepath.Join(wsWin, "data"), nb+"/20261227000010-cwin.sy", []byte(`{"ID":"20261227000010-cwin","Properties":{"title":"并发电脑"}}`))
	writeModelTestFile(t, filepath.Join(wsAnd, "data"), nb+"/20261227000011-cand.sy", []byte(`{"ID":"20261227000011-cand","Properties":{"title":"并发手机"}}`))
	var wg sync.WaitGroup
	var wErr, aErr error
	wg.Add(2)
	go func() { defer wg.Done(); _, wErr = SyncOSSWorkspaceCore(ctx, winOpts) }()
	go func() { defer wg.Done(); _, aErr = SyncOSSWorkspaceCore(ctx, andOpts) }()
	wg.Wait()
	if wErr != nil || aErr != nil {
		t.Fatalf("concurrent dual-device sync failed: wErr=%v aErr=%v", wErr, aErr)
	}
	// 再各同步一次收敛到最新序列
	if _, err := SyncOSSWorkspaceCore(ctx, winOpts); err != nil {
		t.Fatal(err)
	}
	if _, err := SyncOSSWorkspaceCore(ctx, andOpts); err != nil {
		t.Fatal(err)
	}
	for label, ws := range map[string]string{"win": wsWin, "and": wsAnd} {
		if _, err := os.Stat(filepath.Join(ws, "data", nb, "20261227000010-cwin.sy")); err != nil {
			t.Fatalf("%s missing concurrent win doc: %v", label, err)
		}
		if _, err := os.Stat(filepath.Join(ws, "data", nb, "20261227000011-cand.sy")); err != nil {
			t.Fatalf("%s missing concurrent and doc: %v", label, err)
		}
	}

	// 6. 恢复副本工作空间必须阻断 OSS 双向同步，且全程零 DeleteObject 调用
	wsIsolated := t.TempDir()
	if err := backuprepo.MarkLANIsolated(wsIsolated, backuprepo.LANIsolationState{
		Isolated: true, SourceRepoID: repoID, SourceDeviceID: "win-30", SourceSnapshotID: "snap-1",
	}); err != nil {
		t.Fatal(err)
	}
	isoOpts := winOpts
	isoOpts.WorkspaceDir = wsIsolated
	if _, err := SyncOSSWorkspaceCore(ctx, isoOpts); err == nil {
		t.Fatal("expected restored backup workspace to block OSS bidirectional sync")
	}
	if store.deleteCalls.Load() != 0 {
		t.Fatalf("expected zero DeleteObject calls across entire sync lifecycle, got %d", store.deleteCalls.Load())
	}
}

func TestStep30LiveOSSBidirectionalSyncAndZeroPlaintext(t *testing.T) {
	resetCloudBackupTestState(t)
	t.Cleanup(func() { resetCloudBackupTestState(t) })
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

	randBuf := make([]byte, 4)
	_, _ = rand.Read(randBuf)
	runPrefix := fmt.Sprintf("%s/p30-%s-%s", strings.Trim(live.TestPrefix, "/"), time.Now().UTC().Format("20060102T150405Z"), hex.EncodeToString(randBuf))

	rawStore, err := backuprepo.NewOSSStore(backuprepo.OSSConfig{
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
		cCtx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		items, _ := rawStore.List(cCtx, "")
		for _, item := range items {
			_ = rawStore.Delete(cCtx, item.Key)
		}
		rem, _ := rawStore.List(cCtx, "")
		t.Logf("LIVE_P30_CLEANUP prefix=%s deleted=%d remaining=%d", runPrefix, len(items), len(rem))
	})

	// 同步全程套上 noDeleteSyncStore，证明真实 OSS 双向同步不需要任何 DeleteObject 权限
	syncStore := &noDeleteSyncStore{ObjectStore: rawStore}
	masterKey := make([]byte, backuprepo.MasterKeySize)
	if _, err := rand.Read(masterKey); err != nil {
		t.Fatal(err)
	}
	repoID := "live-sync-30"
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	wsWin := t.TempDir()
	wsAnd := t.TempDir()
	nb := "20260101000000-nb30live"
	avRel := "storage/av/20261227000030-av30.json"

	baseRows := []struct{ ID, Name, Amt string }{{"r1", "真实OSS基础账目", "50"}}
	writeModelTestFile(t, filepath.Join(wsWin, "data"), nb+"/.siyuan/conf.json", []byte(`{"name":"2026真实OSS同步本"}`))
	writeModelTestFile(t, filepath.Join(wsWin, "data"), nb+"/20261227000001-live.sy", []byte(`{"ID":"20261227000001-live","Properties":{"title":"2026真实OSS双向同步笔记"}}`))
	writeModelTestFile(t, filepath.Join(wsWin, "data"), avRel, makeStep30LedgerJSON(baseRows))

	winOpts := OSSSyncOptions{
		Store: syncStore, RepoID: repoID, MasterKey: masterKey,
		DeviceID: "win-live-30", DeviceName: "WinLive30", DeviceOS: "windows",
		WorkspaceDir: wsWin, SkipLiveRefresh: true,
	}
	andOpts := OSSSyncOptions{
		Store: syncStore, RepoID: repoID, MasterKey: masterKey,
		DeviceID: "and-live-30", DeviceName: "AndroidLive30", DeviceOS: "android",
		WorkspaceDir: wsAnd, SkipLiveRefresh: true,
	}

	r1, err := SyncOSSWorkspaceCore(ctx, winOpts)
	if err != nil || r1.HeadSeq != 1 {
		t.Fatalf("live Win sync 1 failed: res=%+v err=%v", r1, err)
	}
	r2, err := SyncOSSWorkspaceCore(ctx, andOpts)
	if err != nil || r2.Upserts < 3 {
		t.Fatalf("live Android pull failed: res=%+v err=%v", r2, err)
	}

	// 双端各记一笔新账目并自动按行合并
	writeModelTestFile(t, filepath.Join(wsWin, "data"), avRel, makeStep30LedgerJSON(append(append([]struct{ ID, Name, Amt string }{}, baseRows...), struct{ ID, Name, Amt string }{"r_win_live", "电脑真实记账", "88"})))
	writeModelTestFile(t, filepath.Join(wsAnd, "data"), avRel, makeStep30LedgerJSON(append(append([]struct{ ID, Name, Amt string }{}, baseRows...), struct{ ID, Name, Amt string }{"r_and_live", "手机真实记账", "66"})))

	if _, err := SyncOSSWorkspaceCore(ctx, winOpts); err != nil {
		t.Fatalf("live Win sync 2 failed: %v", err)
	}
	rM, err := SyncOSSWorkspaceCore(ctx, andOpts)
	if err != nil || len(rM.Merged) != 1 || len(rM.Blocked) != 0 {
		t.Fatalf("live Android auto ledger merge failed: res=%+v err=%v", rM, err)
	}
	if _, err := SyncOSSWorkspaceCore(ctx, winOpts); err != nil {
		t.Fatalf("live Win pull merged failed: %v", err)
	}
	rawWinAV, err := os.ReadFile(filepath.Join(wsWin, "data", filepath.FromSlash(avRel)))
	if err != nil || !strings.Contains(string(rawWinAV), "电脑真实记账") || !strings.Contains(string(rawWinAV), "手机真实记账") {
		t.Fatalf("live Win merged ledger missing rows: %q err=%v", rawWinAV, err)
	}

	// 快速远程检测（无新变化应返回 changed=false）
	lSeq, rSeq, changed, err := CheckOSSSyncRemoteUpdate(ctx, syncStore, repoID, masterKey, wsWin)
	if err != nil || changed || lSeq != rSeq || rSeq < 3 {
		t.Fatalf("live CheckOSSSyncRemoteUpdate unexpected: lSeq=%d rSeq=%d changed=%v err=%v", lSeq, rSeq, changed, err)
	}
	if syncStore.deleteCalls.Load() != 0 {
		t.Fatalf("expected zero DeleteObject calls in live OSS sync, got %d", syncStore.deleteCalls.Load())
	}

	// 云端零明文泄露审计
	items, err := rawStore.List(ctx, "")
	if err != nil || len(items) == 0 {
		t.Fatalf("list live OSS objects failed: len=%d err=%v", len(items), err)
	}
	forbidden := []string{"2026真实OSS双向同步笔记", "电脑真实记账", "手机真实记账", "r_win_live", "r_and_live", "storage/av", "WinLive30", "AndroidLive30"}
	for _, item := range items {
		body, err := rawStore.Get(ctx, item.Key)
		if err != nil {
			t.Fatal(err)
		}
		for _, needle := range forbidden {
			if bytes.Contains(body, []byte(needle)) {
				t.Fatalf("live OSS plaintext leak in %s: contains %q", item.Key, needle)
			}
		}
	}
	t.Logf("LIVE_P30_AUDIT objects=%d head_seq=%d delete_calls=%d plaintext_leaks=0", len(items), rSeq, syncStore.deleteCalls.Load())
}

func TestStep31OSSSyncDesktopAndMobileServiceStatus(t *testing.T) {
	if !backuprepo.LocalSecretProtectionSupported() {
		t.Skip("Windows DPAPI required")
	}
	resetCloudBackupTestState(t)
	t.Cleanup(func() { resetCloudBackupTestState(t) })
	t.Setenv("LOCALAPPDATA", t.TempDir())

	rawSt := OSSSyncStatusDesktop()
	var st OSSSyncStatusInfo
	if err := json.Unmarshal([]byte(rawSt), &st); err != nil || !st.OK || st.VaultUnlocked {
		t.Fatalf("expected unconfigured desktop OSS sync status, got %s err=%v", rawSt, err)
	}
	if resp := OSSSyncRunDesktop("[]"); !strings.Contains(resp, "解锁仓库") {
		t.Fatalf("expected locked vault error from OSSSyncRunDesktop, got %s", resp)
	}
	if resp := OSSSyncReadRecoveryDesktop("bad-ticket"); !strings.Contains(resp, "invalid") {
		t.Fatalf("expected invalid ticket rejection, got %s", resp)
	}
	mStRaw := OSSSyncStatusMobile(`{"region":"cn-chengdu","bucket":"demo-bucket","repoID":"r31","hasCredentials":true,"vaultUnlocked":true}`)
	var mSt OSSSyncStatusInfo
	if err := json.Unmarshal([]byte(mStRaw), &mSt); err != nil || !mSt.OK || !mSt.VaultUnlocked || mSt.RepoID != "r31" {
		t.Fatalf("unexpected mobile OSS sync status: %s err=%v", mStRaw, err)
	}
}
