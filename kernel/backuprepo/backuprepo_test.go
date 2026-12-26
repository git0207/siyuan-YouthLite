// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package backuprepo

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func testFastKDF() KDFParams {
	return KDFParams{
		Algorithm: "argon2id",
		Time:      1,
		MemoryKiB: 16 * 1024,
		Threads:   2,
	}
}

func makeDeterministicBlob(seed byte, size int) []byte {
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

func writeTestFile(t *testing.T, root, rel string, content []byte) {
	t.Helper()
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, content, 0644); err != nil {
		t.Fatal(err)
	}
}

func makeDocSY(docID, title, body, assetLink, avID string) []byte {
	children := []map[string]any{
		{
			"ID":   docID + "-p1",
			"Type": "NodeParagraph",
			"Children": []map[string]any{
				{"Type": "NodeText", "Data": body},
			},
		},
	}
	if assetLink != "" {
		children = append(children, map[string]any{
			"ID":   docID + "-p2",
			"Type": "NodeParagraph",
			"Children": []map[string]any{
				{"Type": "NodeText", "Data": "![photo](" + assetLink + ")"},
			},
		})
	}
	if avID != "" {
		children = append(children, map[string]any{
			"ID":          docID + "-av1",
			"Type":        "NodeAttributeView",
			"AttributeViewID":   avID,
			"AttributeViewType": "table",
		})
	}
	doc := map[string]any{
		"ID":   docID,
		"Spec": "1",
		"Type": "NodeDocument",
		"Properties": map[string]string{
			"id":      docID,
			"title":   title,
			"updated": "20261226220000",
		},
		"Children": children,
	}
	b, _ := json.MarshalIndent(doc, "", "  ")
	return b
}

type ledgerEntry struct {
	RowID  string
	Title  string
	Type   string
	Amount float64
	Note   string
	Date   int64
	Flag   bool
}

func makeLedgerAV(avID string, entries []ledgerEntry) []byte {
	var itemIDs []string
	var titleVals, typeVals, amountVals, noteVals, dateVals, flagVals []map[string]any
	for _, e := range entries {
		itemIDs = append(itemIDs, e.RowID)
		titleVals = append(titleVals, map[string]any{"blockID": e.RowID, "type": "block", "block": map[string]any{"id": e.RowID, "content": e.Title}})
		typeVals = append(typeVals, map[string]any{"blockID": e.RowID, "type": "select", "mSelect": []map[string]any{{"content": e.Type}}})
		amountVals = append(amountVals, map[string]any{"blockID": e.RowID, "type": "number", "number": map[string]any{"content": e.Amount, "isNotEmpty": true}})
		noteVals = append(noteVals, map[string]any{"blockID": e.RowID, "type": "text", "text": map[string]any{"content": e.Note}})
		dateVals = append(dateVals, map[string]any{"blockID": e.RowID, "type": "date", "date": map[string]any{"content": e.Date, "isNotEmpty": true}})
		flagVals = append(flagVals, map[string]any{"blockID": e.RowID, "type": "checkbox", "checkbox": map[string]any{"checked": e.Flag}})
	}
	av := map[string]any{
		"spec": 2,
		"id":   avID,
		"name": "2026年度记账",
		"keyValues": []map[string]any{
			{"key": map[string]any{"id": "k-content", "name": "内容", "type": "block"}, "values": titleVals},
			{"key": map[string]any{"id": "k-type", "name": "类型", "type": "select"}, "values": typeVals},
			{"key": map[string]any{"id": "k-amount", "name": "金额", "type": "number", "numberFormat": "CNY"}, "values": amountVals},
			{"key": map[string]any{"id": "k-note", "name": "备注", "type": "text"}, "values": noteVals},
			{"key": map[string]any{"id": "k-date", "name": "日期", "type": "date"}, "values": dateVals},
			{"key": map[string]any{"id": "k-flag", "name": "flag", "type": "checkbox"}, "values": flagVals},
		},
		"views": []map[string]any{
			{"id": "v-table", "name": "表格视图", "type": "table", "itemIds": itemIDs},
			{"id": "v-calendar", "name": "月历视图", "type": "calendar", "itemIds": itemIDs},
			{"id": "v-kanban", "name": "看板视图", "type": "kanban", "itemIds": itemIDs},
		},
	}
	b, _ := json.MarshalIndent(av, "", "  ")
	return b
}

func parseLedgerSumAndCounts(t *testing.T, raw []byte) (rows int, cols int, views int, sum float64) {
	t.Helper()
	var doc struct {
		KeyValues []struct {
			Key struct {
				Name string `json:"name"`
			} `json:"key"`
			Values []struct {
				Number *struct {
					Content float64 `json:"content"`
				} `json:"number"`
			} `json:"values"`
		} `json:"keyValues"`
		Views []any `json:"views"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse ledger failed: %v", err)
	}
	cols = len(doc.KeyValues)
	views = len(doc.Views)
	for _, kv := range doc.KeyValues {
		if kv.Key.Name == "金额" {
			rows = len(kv.Values)
			for _, v := range kv.Values {
				if v.Number != nil {
					sum += v.Number.Content
				}
			}
		}
	}
	return rows, cols, views, sum
}

func hashDirectoryFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	hashes := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		hashes[filepath.ToSlash(rel)] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return hashes
}

func populateSampleWorkspace(t *testing.T, ws string, sharedLargePhoto []byte) {
	t.Helper()
	data := filepath.Join(ws, "data")
	nb := "20260101000000-nb00001"
	avID := "20260101000001-av00001"

	// 1. 笔记本配置与多级子页面层级：2026年 record -> 2026.12 record -> 2026.12.26
	writeTestFile(t, data, nb+"/.siyuan/conf.json", []byte(`{"name":"2026年度记录","icon":"1f4d3","closed":false}`))
	writeTestFile(t, data, nb+"/20260101000010-year001.sy", makeDocSY("20260101000010-year001", "2026年 record", "年度总览与账本入口", "", avID))
	writeTestFile(t, data, nb+"/20260101000010-year001/20261201000010-mon0012.sy", makeDocSY("20261201000010-mon0012", "2026.12 record", "十二月目录页", "", ""))
	writeTestFile(t, data, nb+"/20260101000010-year001/20261201000010-mon0012/20261226000010-day0026.sy",
		makeDocSY("20261226000010-day0026", "2026.12.26", "机密日记正文_SECRET_DIARY_ALPHA", "assets/photo-shared-large.png", ""))

	// 2. 大图（>512KiB，触发 Dejavu 多分块）与小图附件
	writeTestFile(t, data, "assets/photo-shared-large.png", sharedLargePhoto)
	writeTestFile(t, data, "assets/photo-small.png", makeDeterministicBlob(2, 64*1024))

	// 3. 多维表格年度账本
	writeTestFile(t, data, "storage/av/"+avID+".json", makeLedgerAV(avID, []ledgerEntry{
		{RowID: "row-1", Title: "超市采购", Type: "饮食", Amount: 100.50, Note: "日常", Date: 1798243200000, Flag: true},
		{RowID: "row-2", Title: "宽带续费", Type: "固定支出", Amount: 250.25, Note: "年付", Date: 1798243200000, Flag: false},
		{RowID: "row-3", Title: "书店购书", Type: "学习", Amount: 88.00, Note: "技术书", Date: 1798243200000, Flag: true},
	}))

	// 4. 模板、自定义表情与闪卡数据
	writeTestFile(t, data, "templates/daily.md", []byte("## 今日记录\n- 事项\n"))
	writeTestFile(t, data, "emojis/custom-star.png", makeDeterministicBlob(3, 4096))
	writeTestFile(t, data, "storage/riff/decks.json", []byte(`{"decks":[{"id":"deck-1","name":"英语单词"}]}`))

	// 5. 应被排除的文件，以及试图屏蔽笔记的 syncignore（必须不能导致云端漏备！）
	writeTestFile(t, data, ".siyuan/conf.json", []byte(`{"legacy":"should-not-backup"}`))
	writeTestFile(t, data, ".siyuan/syncignore", []byte(nb+"/**\nassets/**\n"))
	writeTestFile(t, data, ".siyuan/filesys_status_check/probe.txt", []byte("probe"))
	writeTestFile(t, data, "storage/local.json", []byte(`{"local-only":true}`))
	writeTestFile(t, data, "storage/recent-doc.json", []byte(`[]`))
	writeTestFile(t, data, "storage/ref-used.json", []byte(`[]`))
	writeTestFile(t, data, "storage/view-state.json", []byte(`{"open":1}`))
	writeTestFile(t, data, "plugins/sample-plugin/plugin.json", []byte(`{"name":"sample"}`))
	writeTestFile(t, data, "themes/sample-theme/theme.css", []byte(`body{}`))
	writeTestFile(t, data, "icons/sample-icon/icon.js", []byte(`// icon`))
	writeTestFile(t, data, "widgets/sample-widget/index.html", []byte(`<html></html>`))
	writeTestFile(t, data, "storage/petal/sample/config.json", []byte(`{}`))
	writeTestFile(t, data, "storage/snippets/custom.css", []byte(`a{}`))
	writeTestFile(t, data, ".hidden-dir/ignored.txt", []byte("hidden"))
	writeTestFile(t, data, "scratch.tmp", []byte("temp"))

	// 6. 同工作空间下的原生 repo/ 与 lan-repo/（用于验证备份仓库不干扰它们）
	writeTestFile(t, ws, "repo/marker.txt", []byte("native-repo-untouched"))
	writeTestFile(t, ws, "lan-repo/marker.txt", []byte("lan-repo-untouched"))
}

func assertNoPlaintextLeakInCloud(t *testing.T, cloudRoot string, forbidden ...string) {
	t.Helper()
	err := filepath.WalkDir(cloudRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		// vault.json 允许存放非敏感结构字段（repoID、KDF 参数、密文主密钥），不含用户笔记/设备信息。
		if filepath.Base(p) == "vault.json" {
			return nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, needle := range forbidden {
			if bytes.Contains(raw, []byte(needle)) {
				t.Fatalf("plaintext secret %q leaked in cloud file %s", needle, p)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestStep25FullLifecycleIncrementalDedupAndCrossDeviceRestore(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	cloudDir := filepath.Join(root, "simulated-oss")
	store, err := NewLocalDirStore(cloudDir)
	if err != nil {
		t.Fatal(err)
	}

	// 初始化云端加密仓库
	passphrase := "MyStrongBackupPassphrase#2026"
	vaultCfg, masterKey, recoveryKey, err := InitCloudVault(ctx, store, "repo-step25-main", passphrase, testFastKDF())
	if err != nil {
		t.Fatalf("InitCloudVault failed: %v", err)
	}

	// 准备 Windows 模拟工作空间（含 1.2 MiB 大图、多级子页面、多维表格账本及排除项）
	sharedLargePhoto := makeDeterministicBlob(1, 1200*1024)
	wsWin := filepath.Join(root, "ws-windows")
	populateSampleWorkspace(t, wsWin, sharedLargePhoto)

	// 核查备份范围清点报告
	scopeReport, err := BuildScopeReport(filepath.Join(wsWin, "data"))
	if err != nil {
		t.Fatalf("BuildScopeReport failed: %v", err)
	}
	if scopeReport.IncludedCount != 10 {
		t.Fatalf("unexpected included count=%d (want 10), entries=%+v", scopeReport.IncludedCount, scopeReport.Entries)
	}
	if scopeReport.ExcludedCount != 15 {
		t.Fatalf("unexpected excluded count=%d (want 15), entries=%+v", scopeReport.ExcludedCount, scopeReport.Entries)
	}

	winEngine, err := NewEngine(EngineOptions{
		WorkspaceDir: wsWin,
		RepoID:       vaultCfg.RepoID,
		DeviceID:     "win-desktop-01",
		DeviceName:   "MyWindowsPC_SECRET_NAME",
		DeviceOS:     "windows",
		MasterKey:    masterKey,
		Store:        store,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 验收 1：第一次创建完整加密快照
	store.ResetStats()
	r1, err := winEngine.Backup(ctx, BackupOptions{
		Memo:          "第一次完整加密备份_SECRET_MEMO",
		LastLANSyncAt: 1798280000000,
	})
	if err != nil {
		t.Fatalf("initial backup failed: %v", err)
	}
	if r1.Skipped || r1.FileCount != 10 || r1.UploadedFiles != 10 || r1.UploadedChunks < 10 {
		t.Fatalf("unexpected initial backup result: %+v", r1)
	}
	firstPutBytes := store.Stats().PutBytes
	t.Logf("METRIC_STEP1_INITIAL files=%d chunks=%d put_bytes=%d", r1.FileCount, r1.UploadedChunks, firstPutBytes)

	// 验证云端全量文件无明文泄露（正文、路径、设备名、备注、账本名均已加密）
	assertNoPlaintextLeakInCloud(t, cloudDir,
		"SECRET_DIARY_ALPHA",
		"MyWindowsPC_SECRET_NAME",
		"SECRET_MEMO",
		"2026年度记账",
		"photo-shared-large.png",
		"超市采购",
	)

	// 验收 2：无修改时不生成重复快照、零上传
	store.ResetStats()
	r2, err := winEngine.Backup(ctx, BackupOptions{Memo: "无改动重试"})
	if err != nil {
		t.Fatalf("no-op backup failed: %v", err)
	}
	if !r2.Skipped {
		t.Fatalf("expected second backup with no changes to be skipped, got %+v", r2)
	}
	if store.Stats().PutCount != 0 || store.Stats().PutBytes != 0 {
		t.Fatalf("no-op backup should not upload anything, stats=%+v", store.Stats())
	}

	// 验收 3：修改一篇日记 + 修改账本增加一行（+12.50 -> 合计 451.25），仅上传必要增量
	nb := "20260101000000-nb00001"
	avID := "20260101000001-av00001"
	diaryRel := nb + "/20260101000010-year001/20261201000010-mon0012/20261226000010-day0026.sy"
	time.Sleep(20 * time.Millisecond)
	writeTestFile(t, filepath.Join(wsWin, "data"), diaryRel,
		makeDocSY("20261226000010-day0026", "2026.12.26", "修订后的日记正文_UPDATED_V2", "assets/photo-shared-large.png", ""))
	writeTestFile(t, filepath.Join(wsWin, "data"), "storage/av/"+avID+".json", makeLedgerAV(avID, []ledgerEntry{
		{RowID: "row-1", Title: "超市采购", Type: "饮食", Amount: 100.50, Note: "日常", Date: 1798243200000, Flag: true},
		{RowID: "row-2", Title: "宽带续费", Type: "固定支出", Amount: 250.25, Note: "年付", Date: 1798243200000, Flag: false},
		{RowID: "row-3", Title: "书店购书", Type: "学习", Amount: 88.00, Note: "技术书", Date: 1798243200000, Flag: true},
		{RowID: "row-4", Title: "咖啡", Type: "饮食", Amount: 12.50, Note: "下午茶", Date: 1798246800000, Flag: true},
	}))

	store.ResetStats()
	r3, err := winEngine.Backup(ctx, BackupOptions{Memo: "修改日记和账本", FullCheck: true})
	if err != nil {
		t.Fatalf("incremental edit backup failed: %v", err)
	}
	if r3.Skipped || r3.UploadedFiles != 2 || r3.UploadedChunks != 2 || r3.DeduplicatedFiles != 8 {
		t.Fatalf("expected exact 2 modified files & chunks uploaded, got %+v", r3)
	}
	if store.Stats().PutBytes >= firstPutBytes/10 {
		t.Fatalf("incremental edit uploaded too many bytes: %d vs initial %d", store.Stats().PutBytes, firstPutBytes)
	}
	t.Logf("METRIC_STEP3_EDIT uploaded_files=%d uploaded_chunks=%d dedup_chunks=%d put_bytes=%d",
		r3.UploadedFiles, r3.UploadedChunks, r3.DeduplicatedChunks, store.Stats().PutBytes)

	// 验收 4：新增一张 700 KiB 图片，仅上传新图片相关对象
	newPhoto := makeDeterministicBlob(9, 700*1024)
	writeTestFile(t, filepath.Join(wsWin, "data"), "assets/photo-new-20261226.png", newPhoto)
	store.ResetStats()
	r4, err := winEngine.Backup(ctx, BackupOptions{Memo: "新增一张图片"})
	if err != nil {
		t.Fatalf("new image backup failed: %v", err)
	}
	if r4.Skipped || r4.FileCount != 11 || r4.UploadedFiles != 1 || r4.DeduplicatedFiles != 10 {
		t.Fatalf("expected only 1 new image file uploaded, got %+v", r4)
	}
	if r4.UploadedChunks < 1 || r4.DeduplicatedChunks < 10 {
		t.Fatalf("expected existing chunks deduplicated on image add, got %+v", r4)
	}
	t.Logf("METRIC_STEP4_ADD_IMG uploaded_files=%d uploaded_chunks=%d dedup_chunks=%d put_bytes=%d",
		r4.UploadedFiles, r4.UploadedChunks, r4.DeduplicatedChunks, store.Stats().PutBytes)

	// 验收 5：第二个完全独立的工作空间（模拟 Android 设备）共用同一云端仓库与主密钥，验证跨设备去重
	wsAndroid := filepath.Join(root, "ws-android")
	writeTestFile(t, filepath.Join(wsAndroid, "data"), nb+"/.siyuan/conf.json", []byte(`{"name":"2026年度记录","icon":"1f4d3","closed":false}`))
	writeTestFile(t, filepath.Join(wsAndroid, "data"), "assets/photo-shared-large.png", sharedLargePhoto)
	writeTestFile(t, filepath.Join(wsAndroid, "data"), "assets/photo-new-20261226.png", newPhoto)
	writeTestFile(t, filepath.Join(wsAndroid, "data"), nb+"/20261226000099-android.sy",
		makeDocSY("20261226000099-android", "手机随手记", "在外面用手机记录的独特笔记", "assets/photo-new-20261226.png", ""))

	// 模拟 Android 端只凭云端 vault.json + 恢复密码解锁主密钥
	loadedVault, err := LoadVaultConfig(ctx, store, vaultCfg.RepoID)
	if err != nil {
		t.Fatal(err)
	}
	androidKey, err := UnlockWithPassphrase(loadedVault, passphrase)
	if err != nil {
		t.Fatal(err)
	}
	androidEngine, err := NewEngine(EngineOptions{
		WorkspaceDir: wsAndroid,
		RepoID:       vaultCfg.RepoID,
		DeviceID:     "android-phone-01",
		DeviceName:   "MyAndroidPhone",
		DeviceOS:     "android",
		MasterKey:    androidKey,
		Store:        store,
	})
	if err != nil {
		t.Fatal(err)
	}

	store.ResetStats()
	rAndroid, err := androidEngine.Backup(ctx, BackupOptions{Memo: "手机端独立增量备份"})
	if err != nil {
		t.Fatalf("android backup failed: %v", err)
	}
	// 1.2 MiB + 700 KiB 两张大图分块都已在云端存在，手机端只应上传 1 个新增笔记分块！
	if rAndroid.UploadedChunks != 1 {
		t.Fatalf("expected cross-device dedup to upload only 1 unique chunk (android note), got %+v", rAndroid)
	}
	if rAndroid.DeduplicatedChunks < 2 {
		t.Fatalf("expected shared photo chunks deduplicated across devices, got %+v", rAndroid)
	}
	if store.Stats().PutBytes > 32*1024 {
		t.Fatalf("android cross-device backup uploaded too much (%d bytes); shared photos should be deduplicated", store.Stats().PutBytes)
	}
	t.Logf("METRIC_STEP5_CROSS_DEVICE_ANDROID raw_size=%d uploaded_chunks=%d dedup_chunks=%d put_bytes=%d",
		rAndroid.TotalSize, rAndroid.UploadedChunks, rAndroid.DeduplicatedChunks, store.Stats().PutBytes)

	// 验收 6：删除一篇日记后再次备份，历史快照仍保留该日记
	if err := os.Remove(filepath.Join(wsWin, "data", filepath.FromSlash(diaryRel))); err != nil {
		t.Fatal(err)
	}
	r5AfterDel, err := winEngine.Backup(ctx, BackupOptions{Memo: "误删日记后的快照"})
	if err != nil {
		t.Fatalf("post-delete backup failed: %v", err)
	}
	if r5AfterDel.FileCount != 10 {
		t.Fatalf("expected 10 files after deleting 1 diary, got %d", r5AfterDel.FileCount)
	}

	// 验证原生 repo/ 和 lan-repo/ 丝毫未被备份引擎触碰
	if b, err := os.ReadFile(filepath.Join(wsWin, "repo", "marker.txt")); err != nil || string(b) != "native-repo-untouched" {
		t.Fatalf("native repo was disturbed: %q %v", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(wsWin, "lan-repo", "marker.txt")); err != nil || string(b) != "lan-repo-untouched" {
		t.Fatalf("lan-repo was disturbed: %q %v", b, err)
	}

	// 记录 r4 时的预期文件哈希（保留待删除前状态用于脱离原仓库后的字节级比对）
	expectedWinR4Hashes := map[string]string{}
	// 重写一次临时记录对比 r4 内容（通过 r4 的预期内容直接计算）
	refR4Dir := filepath.Join(root, "ref-r4")
	populateSampleWorkspace(t, refR4Dir, sharedLargePhoto)
	writeTestFile(t, filepath.Join(refR4Dir, "data"), diaryRel,
		makeDocSY("20261226000010-day0026", "2026.12.26", "修订后的日记正文_UPDATED_V2", "assets/photo-shared-large.png", ""))
	writeTestFile(t, filepath.Join(refR4Dir, "data"), "storage/av/"+avID+".json", makeLedgerAV(avID, []ledgerEntry{
		{RowID: "row-1", Title: "超市采购", Type: "饮食", Amount: 100.50, Note: "日常", Date: 1798243200000, Flag: true},
		{RowID: "row-2", Title: "宽带续费", Type: "固定支出", Amount: 250.25, Note: "年付", Date: 1798243200000, Flag: false},
		{RowID: "row-3", Title: "书店购书", Type: "学习", Amount: 88.00, Note: "技术书", Date: 1798243200000, Flag: true},
		{RowID: "row-4", Title: "咖啡", Type: "饮食", Amount: 12.50, Note: "下午茶", Date: 1798246800000, Flag: true},
	}))
	writeTestFile(t, filepath.Join(refR4Dir, "data"), "assets/photo-new-20261226.png", newPhoto)
	refScope, err := BuildScopeReport(filepath.Join(refR4Dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range refScope.Entries {
		if !entry.Included {
			continue
		}
		rel := strings.TrimPrefix(entry.Path, "/")
		b, err := os.ReadFile(filepath.Join(refR4Dir, "data", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(b)
		expectedWinR4Hashes[rel] = hex.EncodeToString(sum[:])
	}
	expectedAndroidHashes := hashDirectoryFiles(t, filepath.Join(wsAndroid, "data"))

	// 验收 7：彻底移除原 Windows 和 Android 工作空间及本地所有仓库！
	if err := os.RemoveAll(wsWin); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(wsAndroid); err != nil {
		t.Fatal(err)
	}

	// 验证双端历史清单完整且互不覆盖（Windows 4 个快照 + Android 1 个快照 = 5 个）
	snaps, err := ListSnapshots(ctx, store, vaultCfg.RepoID, masterKey)
	if err != nil {
		t.Fatalf("ListSnapshots failed: %v", err)
	}
	if len(snaps) != 5 {
		t.Fatalf("expected 5 total snapshots across 2 devices, got %d", len(snaps))
	}

	// 验收 7 & 8：仅凭模拟云端 + 恢复密码，从 r4 重建完整工作空间（找回被删日记、子页面、大图与账本）
	restoredWin := filepath.Join(root, "restored-win-r4")
	resWin, err := RestoreWorkspace(ctx, RestoreOptions{
		Store:              store,
		RepoID:             vaultCfg.RepoID,
		DeviceID:           "win-desktop-01",
		SnapshotID:         r4.SnapshotID,
		Passphrase:         passphrase,
		TargetWorkspaceDir: restoredWin,
	})
	if err != nil {
		t.Fatalf("RestoreWorkspace (Windows r4) failed: %v", err)
	}
	if resWin.RestoredFiles != 11 || !resWin.LANIsolated {
		t.Fatalf("unexpected restore result: %+v", resWin)
	}

	gotWinHashes := hashDirectoryFiles(t, filepath.Join(restoredWin, "data"))
	if len(gotWinHashes) != len(expectedWinR4Hashes) {
		t.Fatalf("restored file count mismatch: got=%d want=%d", len(gotWinHashes), len(expectedWinR4Hashes))
	}
	for rel, wantHash := range expectedWinR4Hashes {
		if gotWinHashes[rel] != wantHash {
			t.Fatalf("restored file %s hash mismatch: got=%s want=%s", rel, gotWinHashes[rel], wantHash)
		}
	}

	// 校验恢复出来的多维表格账本：6列、3视图、4行、金额总计 451.25
	restoredAVRaw, err := os.ReadFile(filepath.Join(restoredWin, "data", "storage", "av", avID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	rows, cols, views, sum := parseLedgerSumAndCounts(t, restoredAVRaw)
	if rows != 4 || cols != 6 || views != 3 || math.Abs(sum-451.25) > 1e-6 {
		t.Fatalf("restored ledger mismatch: rows=%d cols=%d views=%d sum=%.2f", rows, cols, views, sum)
	}

	// 验收 12：恢复出来的工作空间持久隔离局域网同步
	if !IsLANIsolated(restoredWin) {
		t.Fatal("expected restored workspace to be LAN-isolated")
	}
	if err := CheckLANAllowed(restoredWin); !errors.Is(err, ErrRestoreLANIsolated) {
		t.Fatalf("expected ErrRestoreLANIsolated, got %v", err)
	}
	if err := ClearLANIsolation(restoredWin); err != nil {
		t.Fatal(err)
	}
	if IsLANIsolated(restoredWin) || CheckLANAllowed(restoredWin) != nil {
		t.Fatal("expected LAN isolation to be cleared")
	}

	// 验收：仅凭离线恢复密钥恢复 Android 快照（不提供恢复密码）
	restoredAndroid := filepath.Join(root, "restored-android")
	if _, err := RestoreWorkspace(ctx, RestoreOptions{
		Store:              store,
		RepoID:             vaultCfg.RepoID,
		DeviceID:           "android-phone-01",
		SnapshotID:         rAndroid.SnapshotID,
		RecoveryKey:        recoveryKey,
		TargetWorkspaceDir: restoredAndroid,
	}); err != nil {
		t.Fatalf("RestoreWorkspace with offline recovery key failed: %v", err)
	}
	gotAndroidHashes := hashDirectoryFiles(t, filepath.Join(restoredAndroid, "data"))
	for rel, wantHash := range expectedAndroidHashes {
		if gotAndroidHashes[rel] != wantHash {
			t.Fatalf("restored android file %s hash mismatch", rel)
		}
	}

	// 验收：更换恢复密码只重封装主密钥，无需重传任何数据块，旧密码失效、新密码和离线密钥均可用
	newPassphrase := "RotatedPassphrase#2027"
	rotatedCfg, err := RewrapPassphrase(vaultCfg, passphrase, newPassphrase, testFastKDF())
	if err != nil {
		t.Fatalf("RewrapPassphrase failed: %v", err)
	}
	if err := SaveVaultConfig(ctx, store, rotatedCfg, false); err != nil {
		t.Fatalf("SaveVaultConfig rotated failed: %v", err)
	}
	if _, err := RestoreWorkspace(ctx, RestoreOptions{
		Store:              store,
		RepoID:             vaultCfg.RepoID,
		DeviceID:           "win-desktop-01",
		SnapshotID:         r1.SnapshotID,
		Passphrase:         passphrase,
		TargetWorkspaceDir: filepath.Join(root, "restored-old-pass"),
	}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected old passphrase to fail after rotation, got %v", err)
	}
	if _, err := RestoreWorkspace(ctx, RestoreOptions{
		Store:              store,
		RepoID:             vaultCfg.RepoID,
		DeviceID:           "win-desktop-01",
		SnapshotID:         r1.SnapshotID,
		Passphrase:         newPassphrase,
		TargetWorkspaceDir: filepath.Join(root, "restored-new-pass"),
	}); err != nil {
		t.Fatalf("expected new passphrase to restore cleanly, got %v", err)
	}
}

func TestStep25SecurityCorruptionAndInterruptionSafety(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	cloudDir := filepath.Join(root, "simulated-oss")
	store, err := NewLocalDirStore(cloudDir)
	if err != nil {
		t.Fatal(err)
	}

	passphrase := "CorrectHorseBatteryStaple!99"
	vaultCfg, masterKey, recoveryKey, err := InitCloudVault(ctx, store, "repo-step25-safety", passphrase, testFastKDF())
	if err != nil {
		t.Fatal(err)
	}

	ws := filepath.Join(root, "ws-formal")
	populateSampleWorkspace(t, ws, makeDeterministicBlob(5, 600*1024))
	formalBefore := hashDirectoryFiles(t, filepath.Join(ws, "data"))

	engine, err := NewEngine(EngineOptions{
		WorkspaceDir: ws,
		RepoID:       vaultCfg.RepoID,
		DeviceID:     "win-safety",
		DeviceName:   "SafetyPC",
		DeviceOS:     "windows",
		MasterKey:    masterKey,
		Store:        store,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 验收 11a：上传中途中断 -> 云端不可见未完成快照；无新改动时再次备份自动续传并发布成功
	putCalls := 0
	store.BeforePut = func(key string, data []byte, opts PutOptions) error {
		putCalls++
		if putCalls == 3 {
			return errors.New("simulated network drop during upload")
		}
		return nil
	}
	if _, err := engine.Backup(ctx, BackupOptions{Memo: "中断测试"}); err == nil {
		t.Fatal("expected interrupted upload to fail")
	}
	store.BeforePut = nil

	snapsBeforeResume, err := ListSnapshots(ctx, store, vaultCfg.RepoID, masterKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapsBeforeResume) != 0 {
		t.Fatalf("incomplete upload must not publish any snapshot, got %d", len(snapsBeforeResume))
	}

	// 无任何本地改动再次运行 Backup，应识别 pending 状态并续传发布成功
	resumedRes, err := engine.Backup(ctx, BackupOptions{Memo: "中断测试"})
	if err != nil {
		t.Fatalf("resumed backup failed: %v", err)
	}
	if !resumedRes.ResumedPending || resumedRes.Skipped {
		t.Fatalf("expected ResumedPending=true and Skipped=false, got %+v", resumedRes)
	}

	// 验收 9：错误恢复密码、篡改离线恢复密钥均拒绝恢复，且不残留目标目录或暂存目录
	wrongTarget := filepath.Join(root, "restore-wrong-pass")
	if _, err := RestoreWorkspace(ctx, RestoreOptions{
		Store:              store,
		RepoID:             vaultCfg.RepoID,
		DeviceID:           "win-safety",
		SnapshotID:         resumedRes.SnapshotID,
		Passphrase:         "WrongPassphrase!",
		TargetWorkspaceDir: wrongTarget,
	}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials for wrong passphrase, got %v", err)
	}
	if _, statErr := os.Stat(wrongTarget); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("wrong passphrase should not create target dir: %v", statErr)
	}
	tamperedRecovery := strings.Replace(recoveryKey, vaultCfg.RepoID, "repo-other", 1)
	if _, err := RestoreWorkspace(ctx, RestoreOptions{
		Store:              store,
		RepoID:             vaultCfg.RepoID,
		DeviceID:           "win-safety",
		SnapshotID:         resumedRes.SnapshotID,
		RecoveryKey:        tamperedRecovery,
		TargetWorkspaceDir: filepath.Join(root, "restore-bad-recovery"),
	}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials for tampered recovery key, got %v", err)
	}

	// 验收 11b：禁止覆盖已有非空正式工作空间
	if _, err := RestoreWorkspace(ctx, RestoreOptions{
		Store:              store,
		RepoID:             vaultCfg.RepoID,
		DeviceID:           "win-safety",
		SnapshotID:         resumedRes.SnapshotID,
		Passphrase:         passphrase,
		TargetWorkspaceDir: ws,
	}); !errors.Is(err, ErrTargetNotEmpty) {
		t.Fatalf("expected ErrTargetNotEmpty when restoring onto existing workspace, got %v", err)
	}

	// 验收 11c：恢复过程中断，自动清理暂存目录，不影响正式工作空间
	getCalls := 0
	store.BeforeGet = func(key string) error {
		if strings.Contains(key, "/objects/") {
			getCalls++
			if getCalls == 4 {
				return errors.New("simulated disconnect during restore")
			}
		}
		return nil
	}
	interruptedTarget := filepath.Join(root, "restore-interrupted")
	if _, err := RestoreWorkspace(ctx, RestoreOptions{
		Store:              store,
		RepoID:             vaultCfg.RepoID,
		DeviceID:           "win-safety",
		SnapshotID:         resumedRes.SnapshotID,
		Passphrase:         passphrase,
		TargetWorkspaceDir: interruptedTarget,
	}); err == nil {
		t.Fatal("expected interrupted restore to fail")
	}
	store.BeforeGet = nil
	if _, statErr := os.Stat(interruptedTarget); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("interrupted restore left target dir behind: %v", statErr)
	}
	entries, _ := os.ReadDir(root)
	for _, ent := range entries {
		if strings.HasPrefix(ent.Name(), ".restore-staging-") {
			t.Fatalf("interrupted restore left staging dir behind: %s", ent.Name())
		}
	}
	formalAfter := hashDirectoryFiles(t, filepath.Join(ws, "data"))
	if fmt.Sprint(formalBefore) != fmt.Sprint(formalAfter) {
		t.Fatal("formal workspace was modified during failed restore")
	}

	// 验收 10a：本地仓库分块损坏或缺失时，拒绝发布新快照
	writeTestFile(t, filepath.Join(ws, "data"), "20260101000000-nb00001/20261226000088-corrupt.sy",
		makeDocSY("20261226000088-corrupt", "待破坏测试页", "用于验证上传前本地分块校验", "", ""))
	pendingCorrupt, skipped, _, err := engine.PrepareSnapshot(ctx, BackupOptions{Memo: "破坏前快照"})
	if err != nil || skipped || pendingCorrupt == nil {
		t.Fatalf("PrepareSnapshot failed: pending=%v skipped=%v err=%v", pendingCorrupt, skipped, err)
	}
	// 找到本地 objects 目录中的一个对象并篡改 1 字节
	localObjs, err := filepath.Glob(filepath.Join(engine.LocalRepoDir(), "objects", "*", "*"))
	if err != nil || len(localObjs) == 0 {
		t.Fatalf("no local objects found: %v", err)
	}
	origLocalObjPath := localObjs[0]
	origLocalObjBytes, err := os.ReadFile(origLocalObjPath)
	if err != nil {
		t.Fatal(err)
	}
	corruptedLocal := append([]byte(nil), origLocalObjBytes...)
	corruptedLocal[len(corruptedLocal)-1] ^= 0xFF
	if err := os.WriteFile(origLocalObjPath, corruptedLocal, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.UploadSnapshot(ctx, pendingCorrupt, BackupOptions{}); !errors.Is(err, ErrCorruptObject) {
		t.Fatalf("expected ErrCorruptObject on corrupted local object before upload, got %v", err)
	}
	// 恢复原文件并改为删除本地对象测试缺失检测
	if err := os.Remove(origLocalObjPath); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.UploadSnapshot(ctx, pendingCorrupt, BackupOptions{}); !errors.Is(err, ErrMissingObject) {
		t.Fatalf("expected ErrMissingObject on missing local object before upload, got %v", err)
	}
	// 还原本地对象并确认云端仍只有 1 个已发布快照
	if err := os.WriteFile(origLocalObjPath, origLocalObjBytes, 0644); err != nil {
		t.Fatal(err)
	}
	snapsNow, err := ListSnapshots(ctx, store, vaultCfg.RepoID, masterKey)
	if err != nil || len(snapsNow) != 1 {
		t.Fatalf("failed uploads must not publish broken snapshots, got count=%d err=%v", len(snapsNow), err)
	}

	// 验收 10b：云端对象篡改、ID 替换攻击和缺失均被恢复校验安全拦截
	cloudObjs, err := store.List(ctx, CloudRootPrefix+"/"+vaultCfg.RepoID+"/objects/")
	if err != nil || len(cloudObjs) < 2 {
		t.Fatalf("expected at least 2 cloud objects, got %d err=%v", len(cloudObjs), err)
	}
	targetObjKey := cloudObjs[0].Key
	otherObjKey := cloudObjs[1].Key
	origCloudBytes, err := store.Get(ctx, targetObjKey)
	if err != nil {
		t.Fatal(err)
	}
	otherCloudBytes, err := store.Get(ctx, otherObjKey)
	if err != nil {
		t.Fatal(err)
	}

	// 1) 云端对象比特翻转 -> AES-GCM 认证失败
	flipped := append([]byte(nil), origCloudBytes...)
	flipped[len(flipped)-1] ^= 0x01
	if err := store.Put(ctx, targetObjKey, flipped, PutOptions{ForbidOverwrite: false}); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreWorkspace(ctx, RestoreOptions{
		Store:              store,
		RepoID:             vaultCfg.RepoID,
		DeviceID:           "win-safety",
		SnapshotID:         resumedRes.SnapshotID,
		Passphrase:         passphrase,
		TargetWorkspaceDir: filepath.Join(root, "restore-bitflip"),
	}); !errors.Is(err, ErrCorruptObject) {
		t.Fatalf("expected ErrCorruptObject on bit-flipped cloud object, got %v", err)
	}

	// 2) 云端对象替换为同一仓库内另一个合法加密对象（合法 GCM 标签但哈希/ID 不匹配）-> 内容哈希绑定校验失败
	if err := store.Put(ctx, targetObjKey, otherCloudBytes, PutOptions{ForbidOverwrite: false}); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreWorkspace(ctx, RestoreOptions{
		Store:              store,
		RepoID:             vaultCfg.RepoID,
		DeviceID:           "win-safety",
		SnapshotID:         resumedRes.SnapshotID,
		Passphrase:         passphrase,
		TargetWorkspaceDir: filepath.Join(root, "restore-swapped"),
	}); !errors.Is(err, ErrCorruptObject) {
		t.Fatalf("expected ErrCorruptObject on swapped cloud object, got %v", err)
	}

	// 3) 云端对象缺失 -> 返回 ErrMissingObject
	if err := store.Delete(ctx, targetObjKey); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreWorkspace(ctx, RestoreOptions{
		Store:              store,
		RepoID:             vaultCfg.RepoID,
		DeviceID:           "win-safety",
		SnapshotID:         resumedRes.SnapshotID,
		Passphrase:         passphrase,
		TargetWorkspaceDir: filepath.Join(root, "restore-missing"),
	}); !errors.Is(err, ErrMissingObject) {
		t.Fatalf("expected ErrMissingObject on missing cloud object, got %v", err)
	}
}

func TestStep25ConcurrentDualDeviceUpload(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := NewLocalDirStore(filepath.Join(root, "simulated-oss"))
	if err != nil {
		t.Fatal(err)
	}
	vaultCfg, masterKey, _, err := InitCloudVault(ctx, store, "repo-step25-concurrent", "ConcurrentPass#2026", testFastKDF())
	if err != nil {
		t.Fatal(err)
	}

	sharedPhoto := makeDeterministicBlob(11, 900*1024)
	wsA := filepath.Join(root, "ws-a")
	wsB := filepath.Join(root, "ws-b")
	writeTestFile(t, filepath.Join(wsA, "data"), "assets/shared.png", sharedPhoto)
	writeTestFile(t, filepath.Join(wsA, "data"), "20260101000000-nb00001/20261226000001-a.sy", makeDocSY("20261226000001-a", "A端笔记", "Windows 并发笔记", "assets/shared.png", ""))
	writeTestFile(t, filepath.Join(wsB, "data"), "assets/shared.png", sharedPhoto)
	writeTestFile(t, filepath.Join(wsB, "data"), "20260101000000-nb00001/20261226000002-b.sy", makeDocSY("20261226000002-b", "B端笔记", "Android 并发笔记", "assets/shared.png", ""))

	engA, err := NewEngine(EngineOptions{WorkspaceDir: wsA, RepoID: vaultCfg.RepoID, DeviceID: "win-concurrent", DeviceName: "Win", DeviceOS: "windows", MasterKey: masterKey, Store: store})
	if err != nil {
		t.Fatal(err)
	}
	engB, err := NewEngine(EngineOptions{WorkspaceDir: wsB, RepoID: vaultCfg.RepoID, DeviceID: "android-concurrent", DeviceName: "Android", DeviceOS: "android", MasterKey: masterKey, Store: store})
	if err != nil {
		t.Fatal(err)
	}

	// 两端并发执行完整两阶段备份（注意 Dejavu 内部有包级锁处理本地索引，上传阶段完全并发竞争云端同名对象）
	var wg sync.WaitGroup
	var resA, resB *BackupResult
	var errA, errB error
	wg.Add(2)
	go func() {
		defer wg.Done()
		resA, errA = engA.Backup(ctx, BackupOptions{Memo: "A并发备份"})
	}()
	go func() {
		defer wg.Done()
		resB, errB = engB.Backup(ctx, BackupOptions{Memo: "B并发备份"})
	}()
	wg.Wait()
	if errA != nil || errB != nil {
		t.Fatalf("concurrent dual-device backup failed: errA=%v errB=%v", errA, errB)
	}

	snaps, err := ListSnapshots(ctx, store, vaultCfg.RepoID, masterKey)
	if err != nil || len(snaps) != 2 {
		t.Fatalf("expected 2 independent snapshots after concurrent upload, got %d err=%v", len(snaps), err)
	}

	// 两端快照均可独立完整恢复
	for _, item := range []struct {
		dev, snap, wantDoc string
	}{
		{"win-concurrent", resA.SnapshotID, "20260101000000-nb00001/20261226000001-a.sy"},
		{"android-concurrent", resB.SnapshotID, "20260101000000-nb00001/20261226000002-b.sy"},
	} {
		outDir := filepath.Join(root, "restore-"+item.dev)
		if _, err := RestoreWorkspace(ctx, RestoreOptions{
			Store:              store,
			RepoID:             vaultCfg.RepoID,
			DeviceID:           item.dev,
			SnapshotID:         item.snap,
			Passphrase:         "ConcurrentPass#2026",
			TargetWorkspaceDir: outDir,
		}); err != nil {
			t.Fatalf("restore %s failed: %v", item.dev, err)
		}
		if _, err := os.Stat(filepath.Join(outDir, "data", filepath.FromSlash(item.wantDoc))); err != nil {
			t.Fatalf("expected doc %s missing in %s: %v", item.wantDoc, item.dev, err)
		}
	}
}

func TestStep25TamperedIndexAndFailClosedIsolation(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := NewLocalDirStore(filepath.Join(root, "simulated-oss"))
	if err != nil {
		t.Fatal(err)
	}
	vaultCfg, masterKey, _, err := InitCloudVault(ctx, store, "repo-step25-aad", "AADPass#2026", testFastKDF())
	if err != nil {
		t.Fatal(err)
	}

	ws := filepath.Join(root, "ws-aad")
	writeTestFile(t, filepath.Join(ws, "data"), "20260101000000-nb00001/doc1.sy", makeDocSY("20261226000011-d1", "V1", "first version", "", ""))
	eng, err := NewEngine(EngineOptions{WorkspaceDir: ws, RepoID: vaultCfg.RepoID, DeviceID: "win-aad", MasterKey: masterKey, Store: store})
	if err != nil {
		t.Fatal(err)
	}
	r1, err := eng.Backup(ctx, BackupOptions{Memo: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	writeTestFile(t, filepath.Join(ws, "data"), "20260101000000-nb00001/doc1.sy", makeDocSY("20261226000011-d1", "V2", "second version modified", "", ""))
	r2, err := eng.Backup(ctx, BackupOptions{Memo: "v2", FullCheck: true})
	if err != nil {
		t.Fatal(err)
	}

	// 将云端 r1 的加密索引替换为 r2 的加密索引（同主密钥、合法 GCM，但 AAD 绑定 indexID 与 hash 均不匹配）
	k1, _ := CloudIndexKey(vaultCfg.RepoID, r1.IndexID)
	k2, _ := CloudIndexKey(vaultCfg.RepoID, r2.IndexID)
	raw2, err := store.Get(ctx, k2)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, k1, raw2, PutOptions{ForbidOverwrite: false}); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreWorkspace(ctx, RestoreOptions{
		Store:              store,
		RepoID:             vaultCfg.RepoID,
		DeviceID:           "win-aad",
		SnapshotID:         r1.SnapshotID,
		Passphrase:         "AADPass#2026",
		TargetWorkspaceDir: filepath.Join(root, "restore-swapped-index"),
	}); !errors.Is(err, ErrCorruptObject) {
		t.Fatalf("expected ErrCorruptObject when index swapped, got %v", err)
	}

	// 验证损坏的 lan-isolation.json 采取 fail-closed（仍禁止 LAN 同步）
	corruptWS := filepath.Join(root, "ws-corrupt-iso")
	writeTestFile(t, corruptWS, lanIsolationRelativePath, []byte("{not valid json"))
	if !IsLANIsolated(corruptWS) {
		t.Fatal("expected corrupt lan-isolation marker to fail closed as isolated")
	}
	if err := CheckLANAllowed(corruptWS); !errors.Is(err, ErrRestoreLANIsolated) {
		t.Fatalf("expected ErrRestoreLANIsolated on corrupt marker, got %v", err)
	}

	// 验证目标磁盘空间不足预检（不下载对象、不建目标目录、不影响原工作空间）
	lowDiskTarget := filepath.Join(root, "restore-low-disk")
	store.ResetStats()
	if _, err := RestoreWorkspace(ctx, RestoreOptions{
		Store:              store,
		RepoID:             vaultCfg.RepoID,
		DeviceID:           "win-aad",
		SnapshotID:         r2.SnapshotID,
		MasterKey:          masterKey,
		TargetWorkspaceDir: lowDiskTarget,
		DiskSpaceFn: func(_ string) (uint64, error) {
			return 1024 * 1024, nil // 仅 1 MiB 可用，低于 2*TotalSize + 32 MiB 门槛
		},
	}); !errors.Is(err, ErrInsufficientDiskSpace) {
		t.Fatalf("expected ErrInsufficientDiskSpace, got %v", err)
	}
	if _, statErr := os.Stat(lowDiskTarget); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("low disk failure should not create target dir: %v", statErr)
	}
	// 验证直接使用 MasterKey 恢复与实时进度回调
	var phases []string
	mkTarget := filepath.Join(root, "restore-masterkey-progress")
	resMK, err := RestoreWorkspace(ctx, RestoreOptions{
		Store:              store,
		RepoID:             vaultCfg.RepoID,
		DeviceID:           "win-aad",
		SnapshotID:         r2.SnapshotID,
		MasterKey:          masterKey,
		TargetWorkspaceDir: mkTarget,
		OnProgress: func(p RestoreProgress) {
			if len(phases) == 0 || phases[len(phases)-1] != p.Phase {
				phases = append(phases, p.Phase)
			}
		},
	})
	if err != nil || resMK.RestoredFiles != 1 || !resMK.LANIsolated {
		t.Fatalf("MasterKey restore failed: res=%+v err=%v", resMK, err)
	}
	if len(phases) < 4 || phases[0] != "preflight" || phases[len(phases)-1] != "completed" {
		t.Fatalf("unexpected restore progress phases: %v", phases)
	}
}

func dirSizeBytes(t *testing.T, root string) int64 {
	t.Helper()
	var total int64
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, e := d.Info(); e == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

func kernelAPIPost(t *testing.T, baseURL, endpoint string, payload any) map[string]any {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, baseURL+endpoint, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST %s failed: %v", endpoint, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST %s status=%d body=%s", endpoint, resp.StatusCode, string(raw))
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode %s response failed: %v body=%s", endpoint, err, string(raw))
	}
	if code, ok := out["code"].(float64); ok && code != 0 {
		t.Fatalf("POST %s returned error code=%v msg=%v", endpoint, code, out["msg"])
	}
	return out
}

func startRealKernel(t *testing.T, kernelExe, wd, workspaceDir string) (baseURL string, stop func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	homeDir := t.TempDir()
	cmd := exec.Command(kernelExe,
		"serve",
		"--wd", wd,
		"--workspace", workspaceDir,
		"--home-dir", homeDir,
		"--port", fmt.Sprintf("%d", port),
		"--fixed-port=false",
		"--readonly=false",
		"--accessAuthCode", "",
	)
	var outBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &outBuf
	if err := cmd.Start(); err != nil {
		t.Fatalf("start SiYuan-Kernel.exe failed: %v", err)
	}

	baseURL = fmt.Sprintf("http://127.0.0.1:%d", port)
	deadline := time.Now().Add(25 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		resp, err := http.Post(baseURL+"/api/system/bootProgress", "application/json", bytes.NewReader([]byte("{}")))
		if err == nil {
			raw, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				var prog struct {
					Code int `json:"code"`
					Data struct {
						Progress float64 `json:"progress"`
					} `json:"data"`
				}
				if json.Unmarshal(raw, &prog) == nil && prog.Code == 0 && prog.Data.Progress >= 100 {
					ready = true
					break
				}
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	if !ready {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("SiYuan-Kernel.exe did not become ready in time; logs:\n%s", outBuf.String())
	}

	var stopOnce sync.Once
	stop = func() {
		stopOnce.Do(func() {
			_, _ = http.Post(baseURL+"/api/system/exit", "application/json", bytes.NewReader([]byte("{}")))
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			select {
			case <-done:
			case <-time.After(8 * time.Second):
				_ = cmd.Process.Kill()
				<-done
			}
		})
	}
	t.Cleanup(stop)
	return baseURL, stop
}

func kernelAPIPostRetryReady(t *testing.T, baseURL, endpoint string, payload any) map[string]any {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		req, err := http.NewRequest(http.MethodPost, baseURL+endpoint, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST %s failed: %v", endpoint, err)
		}
		raw, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("decode %s response failed: %v body=%s", endpoint, err, string(raw))
		}
		if code, ok := out["code"].(float64); ok && code != 0 {
			msg, _ := out["msg"].(string)
			if strings.Contains(msg, "not ready") && time.Now().Before(deadline) {
				time.Sleep(250 * time.Millisecond)
				continue
			}
			t.Fatalf("POST %s returned error code=%v msg=%v", endpoint, code, msg)
		}
		return out
	}
}

func TestStep25RealSiYuanKernelRebuildOnRestoredWorkspace(t *testing.T) {
	// 定位本仓库旁的 Windows 24.2 实机内核，验证恢复副本在真实 SiYuan 内核中重建 SQLite 索引与多维表格渲染
	wdAbs, err := filepath.Abs(filepath.Join("..", "..", "..", "Windows-3.9.0-24.2", "resources"))
	if err != nil {
		t.Skip("cannot resolve Windows-3.9.0-24.2 resources dir")
	}
	kernelExe := filepath.Join(wdAbs, "kernel", "SiYuan-Kernel.exe")
	if _, err := os.Stat(kernelExe); err != nil {
		t.Skipf("real SiYuan-Kernel.exe not present at %s, skipping live kernel rebuild test", kernelExe)
	}

	ctx := context.Background()
	root := t.TempDir()
	cloudDir := filepath.Join(root, "simulated-oss")
	store, err := NewLocalDirStore(cloudDir)
	if err != nil {
		t.Fatal(err)
	}
	passphrase := "RealKernelRestore#2026"
	vaultCfg, masterKey, _, err := InitCloudVault(ctx, store, "repo-step25-realkernel", passphrase, testFastKDF())
	if err != nil {
		t.Fatal(err)
	}

	// 1. 启动真实 SiYuan 内核在原始工作空间中创建真实笔记本、三级子页面、附件图片及多维表格块
	wsOrigin := filepath.Join(root, "ws-origin")
	if err := os.MkdirAll(wsOrigin, 0755); err != nil {
		t.Fatal(err)
	}
	baseURL1, stop1 := startRealKernel(t, kernelExe, wdAbs, wsOrigin)

	nbResp := kernelAPIPost(t, baseURL1, "/api/notebook/createNotebook", map[string]any{"name": "2026个人知识库"})
	nbID := nbResp["data"].(map[string]any)["notebook"].(map[string]any)["id"].(string)

	// 创建三级子页面：2026年 record -> 2026.12 record -> 2026.12.26
	_ = kernelAPIPostRetryReady(t, baseURL1, "/api/filetree/createDocWithMd", map[string]any{
		"notebook": nbID,
		"path":     "/2026年 record",
		"markdown": "# 2026年 record\n\n年度目录总览",
	})
	_ = kernelAPIPostRetryReady(t, baseURL1, "/api/filetree/createDocWithMd", map[string]any{
		"notebook": nbID,
		"path":     "/2026年 record/2026.12 record",
		"markdown": "# 2026.12 record\n\n十二月记录",
	})
	dayDocResp := kernelAPIPostRetryReady(t, baseURL1, "/api/filetree/createDocWithMd", map[string]any{
		"notebook": nbID,
		"path":     "/2026年 record/2026.12 record/2026.12.26",
		"markdown": "# 2026.12.26\n\n真实内核创建并备份恢复的日记正文\n\n![样本图片](assets/sample-live.png)",
	})
	dayDocID := dayDocResp["data"].(string)

	// 写入附件图片并插入一个真实属性视图块，通过真实内核 API 创建列与记账行
	writeTestFile(t, filepath.Join(wsOrigin, "data"), "assets/sample-live.png", makeDeterministicBlob(42, 650*1024))
	avID := "20261226001122-liveav1"
	appendResp := kernelAPIPost(t, baseURL1, "/api/block/appendBlock", map[string]any{
		"dataType": "dom",
		"data":     fmt.Sprintf(`<div data-type="NodeAttributeView" data-av-id="%s" data-av-type="table"></div>`, avID),
		"parentID": dayDocID,
	})
	_ = appendResp
	// 触发真实内核初始化该多维表格存储文件，随后通过原生 API 添加「金额」列和两笔账目
	_ = kernelAPIPost(t, baseURL1, "/api/av/renderAttributeView", map[string]any{"id": avID})
	amountKeyID := "20261226001122-kamount"
	_ = kernelAPIPost(t, baseURL1, "/api/av/addAttributeViewKey", map[string]any{
		"avID":          avID,
		"keyID":         amountKeyID,
		"keyName":       "金额",
		"keyType":       "number",
		"keyIcon":       "",
		"previousKeyID": "",
	})
	row1ID := "20261226001122-row0001"
	row2ID := "20261226001122-row0002"
	_ = kernelAPIPost(t, baseURL1, "/api/av/addAttributeViewBlocks", map[string]any{
		"avID": avID,
		"srcs": []map[string]any{
			{"id": row1ID, "itemID": row1ID, "isDetached": true, "content": "午餐"},
			{"id": row2ID, "itemID": row2ID, "isDetached": true, "content": "地铁"},
		},
	})
	_ = kernelAPIPost(t, baseURL1, "/api/av/setAttributeViewBlockAttr", map[string]any{
		"avID":   avID,
		"keyID":  amountKeyID,
		"itemID": row1ID,
		"value":  map[string]any{"number": map[string]any{"content": 38.5, "isNotEmpty": true}},
	})
	_ = kernelAPIPost(t, baseURL1, "/api/av/setAttributeViewBlockAttr", map[string]any{
		"avID":   avID,
		"keyID":  amountKeyID,
		"itemID": row2ID,
		"value":  map[string]any{"number": map[string]any{"content": 6.0, "isNotEmpty": true}},
	})
	// 等待真实内核落盘后优雅退出
	time.Sleep(800 * time.Millisecond)
	stop1()

	avFile := filepath.Join(wsOrigin, "data", "storage", "av", avID+".json")
	if _, err := os.Stat(avFile); err != nil {
		t.Fatalf("expected kernel to persist AV file %s: %v", avFile, err)
	}

	// 2. 用独立 backuprepo 执行完整加密备份并测量空间指标
	eng, err := NewEngine(EngineOptions{
		WorkspaceDir: wsOrigin,
		RepoID:       vaultCfg.RepoID,
		DeviceID:     "win-live-origin",
		DeviceName:   "LiveOriginPC",
		DeviceOS:     "windows",
		MasterKey:    masterKey,
		Store:        store,
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := eng.Backup(ctx, BackupOptions{Memo: "真实内核工作空间全量备份"})
	if err != nil {
		t.Fatalf("backup real workspace failed: %v", err)
	}
	rawDataBytes := dirSizeBytes(t, filepath.Join(wsOrigin, "data"))
	localRepoBytes := dirSizeBytes(t, eng.BackupRootDir())
	cloudBytes := dirSizeBytes(t, cloudDir)
	t.Logf("METRIC raw_data=%d local_backup_repo=%d cloud_total=%d files=%d chunks=%d",
		rawDataBytes, localRepoBytes, cloudBytes, res.FileCount, res.UniqueChunkCount)

	// 3. 彻底销毁原工作空间，只凭模拟云端 + 恢复密码恢复到全新隔离目录
	if err := os.RemoveAll(wsOrigin); err != nil {
		t.Fatal(err)
	}
	wsRestored := filepath.Join(root, "ws-restored-live")
	restoreRes, err := RestoreWorkspace(ctx, RestoreOptions{
		Store:              store,
		RepoID:             vaultCfg.RepoID,
		DeviceID:           "win-live-origin",
		SnapshotID:         res.SnapshotID,
		Passphrase:         passphrase,
		TargetWorkspaceDir: wsRestored,
	})
	if err != nil {
		t.Fatalf("RestoreWorkspace failed: %v", err)
	}
	if !restoreRes.LANIsolated {
		t.Fatal("expected restored live workspace to be LAN-isolated")
	}

	// 4. 在恢复出来的全新工作空间上启动真实 SiYuan 内核，验证索引重建、笔记本、子页面层级、正文、附件及多维表格渲染！
	baseURL2, stop2 := startRealKernel(t, kernelExe, wdAbs, wsRestored)
	defer stop2()

	// 等待索引重建完成并查询 SQL
	var sqlRows []any
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		qResp := kernelAPIPost(t, baseURL2, "/api/query/sql", map[string]any{
			"stmt": "SELECT id, content, hpath FROM blocks WHERE content LIKE '%真实内核创建并备份恢复的日记正文%'",
		})
		if list, ok := qResp["data"].([]any); ok && len(list) > 0 {
			sqlRows = list
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	if len(sqlRows) == 0 {
		t.Fatal("real SiYuan kernel failed to reindex restored diary content")
	}
	row0 := sqlRows[0].(map[string]any)
	if hpath, _ := row0["hpath"].(string); hpath != "/2026年 record/2026.12 record/2026.12.26" {
		t.Fatalf("restored hierarchy hpath mismatch: got=%q", hpath)
	}

	// 验证笔记本列表包含「2026个人知识库」
	lsResp := kernelAPIPost(t, baseURL2, "/api/notebook/lsNotebooks", map[string]any{})
	notebooks := lsResp["data"].(map[string]any)["notebooks"].([]any)
	foundNB := false
	for _, item := range notebooks {
		m := item.(map[string]any)
		if m["id"] == nbID && m["name"] == "2026个人知识库" {
			foundNB = true
			break
		}
	}
	if !foundNB {
		t.Fatalf("restored notebook %s not found in lsNotebooks: %+v", nbID, notebooks)
	}

	// 验证多维表格在真实内核中可正常渲染且保留 2 行记录及准确金额合计（38.5 + 6.0 = 44.5）
	avResp := kernelAPIPost(t, baseURL2, "/api/av/renderAttributeView", map[string]any{"id": avID})
	avData := avResp["data"].(map[string]any)
	viewObj := avData["view"].(map[string]any)
	rows, ok := viewObj["rows"].([]any)
	if !ok || len(rows) < 2 {
		t.Fatalf("restored AV rows mismatch: %+v", viewObj["rows"])
	}
	var liveSum float64
	for _, r := range rows {
		rm := r.(map[string]any)
		for _, cell := range rm["cells"].([]any) {
			val := cell.(map[string]any)["value"].(map[string]any)
			if num, ok := val["number"].(map[string]any); ok {
				if isNotEmpty, _ := num["isNotEmpty"].(bool); isNotEmpty {
					if amt, ok := num["content"].(float64); ok {
						liveSum += amt
					}
				}
			}
		}
	}
	if math.Abs(liveSum-44.5) > 1e-6 {
		t.Fatalf("restored live AV amount sum mismatch: got=%.2f want=44.50", liveSum)
	}

	// 验证附件图片大小完整
	assetInfo, err := os.Stat(filepath.Join(wsRestored, "data", "assets", "sample-live.png"))
	if err != nil || assetInfo.Size() != 650*1024 {
		t.Fatalf("restored asset mismatch: err=%v info=%v", err, assetInfo)
	}
}
