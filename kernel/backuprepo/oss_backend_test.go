// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package backuprepo

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestOSSListVaultIDs(t *testing.T) {
	const prefix = "test/youthlite-backup/"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			if r.URL.Path != "/mock-bucket/"+prefix+"repo-real/config/vault.json" {
				w.WriteHeader(http.StatusNotFound)
			}
			return
		}
		q := r.URL.Query()
		if r.Method != http.MethodGet || q.Get("prefix") != prefix || q.Get("delimiter") != "/" {
			t.Errorf("unexpected request %v", r.URL)
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		if q.Get("continuation-token") == "" {
			fmt.Fprintf(w, "<ListBucketResult><IsTruncated>true</IsTruncated><NextContinuationToken>next</NextContinuationToken><CommonPrefixes><Prefix>%srepo-empty/</Prefix></CommonPrefixes></ListBucketResult>", prefix)
		} else {
			fmt.Fprintf(w, "<ListBucketResult><IsTruncated>false</IsTruncated><CommonPrefixes><Prefix>%srepo-real/</Prefix></CommonPrefixes></ListBucketResult>", prefix)
		}
	}))
	defer srv.Close()
	store, err := NewOSSStore(OSSConfig{Region: "cn-chengdu", Endpoint: srv.URL, Bucket: "mock-bucket", AccessKeyID: "mock-ak", AccessKeySecret: "mock-sk", KeyPrefix: "test", UsePathStyle: true, AllowInsecureHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	ids, err := store.ListVaultIDs(context.Background())
	if err != nil || len(ids) != 1 || ids[0] != "repo-real" {
		t.Fatalf("vaults %v, err %v", ids, err)
	}
}

func TestOSSStoreConfigValidation(t *testing.T) {
	if _, err := NewOSSStore(OSSConfig{
		Region:          "cn-chengdu",
		Endpoint:        "http://oss-cn-chengdu.aliyuncs.com",
		Bucket:          "demo-bucket",
		AccessKeyID:     "ak-dummy",
		AccessKeySecret: "sk-dummy",
	}); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("expected plain HTTP endpoint to be rejected, got %v", err)
	}
	if _, err := NewOSSStore(OSSConfig{
		Region:   "cn-chengdu",
		Endpoint: "oss-cn-chengdu.aliyuncs.com",
		Bucket:   "demo-bucket",
	}); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("expected missing credentials to fail with ErrAccessDenied, got %v", err)
	}
}

func TestOSSStoreMockRetryTimeoutAndErrorMapping(t *testing.T) {
	ctx := context.Background()

	var putAttempts atomic.Int32
	var getCorruptCRC atomic.Bool
	var slowMode atomic.Bool
	var mu sync.Mutex
	objects := map[string][]byte{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if slowMode.Load() {
			time.Sleep(400 * time.Millisecond)
		}
		// path-style: /<bucket>/<key>
		trimmed := strings.TrimPrefix(r.URL.Path, "/")
		parts := strings.SplitN(trimmed, "/", 2)
		key := ""
		if len(parts) == 2 {
			key = parts[1]
		}
		switch r.Method {
		case http.MethodPut:
			if strings.Contains(key, "denied") {
				w.Header().Set("Content-Type", "application/xml")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`<Error><Code>AccessDenied</Code><Message>Access Denied</Message><RequestId>req-403</RequestId></Error>`))
				return
			}
			if strings.Contains(key, "retry-key") {
				n := putAttempts.Add(1)
				if n <= 2 {
					w.Header().Set("Content-Type", "application/xml")
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = w.Write([]byte(`<Error><Code>ServiceUnavailable</Code><Message>Please retry</Message><RequestId>req-503</RequestId></Error>`))
					return
				}
			}
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			defer mu.Unlock()
			if r.Header.Get("x-oss-forbid-overwrite") == "true" {
				if _, exists := objects[key]; exists {
					w.Header().Set("Content-Type", "application/xml")
					w.WriteHeader(http.StatusConflict)
					_, _ = w.Write([]byte(`<Error><Code>FileAlreadyExists</Code><Message>The object you specified already exists</Message><RequestId>req-409</RequestId></Error>`))
					return
				}
			}
			objects[key] = body
			w.WriteHeader(http.StatusOK)
		case http.MethodHead:
			mu.Lock()
			data, ok := objects[key]
			mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			mu.Lock()
			data, ok := objects[key]
			mu.Unlock()
			if !ok {
				w.Header().Set("Content-Type", "application/xml")
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`<Error><Code>NoSuchKey</Code><Message>Not found</Message><RequestId>req-404</RequestId></Error>`))
				return
			}
			if getCorruptCRC.Load() {
				w.Header().Set("x-oss-hash-crc64ecma", "123456789")
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	store, err := NewOSSStore(OSSConfig{
		Region:            "cn-chengdu",
		Endpoint:          srv.URL,
		Bucket:            "mock-bucket",
		AccessKeyID:       "mock-ak",
		AccessKeySecret:   "mock-sk",
		KeyPrefix:         "youthlite-backup-test/mock",
		RetryMaxAttempts:  4,
		UsePathStyle:      true,
		AllowInsecureHTTP: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 瞬态 503 自动重试成功（含请求体倒带）
	payload := []byte("hello-oss-retry-payload")
	if err := store.Put(ctx, "youthlite-backup/r1/retry-key", payload, PutOptions{ForbidOverwrite: true}); err != nil {
		t.Fatalf("expected transient 503 to succeed after retry, got %v", err)
	}
	if got := putAttempts.Load(); got != 3 {
		t.Fatalf("expected 3 attempts (2 retries + 1 success), got %d", got)
	}
	gotBody, err := store.Get(ctx, "youthlite-backup/r1/retry-key")
	if err != nil || !bytes.Equal(gotBody, payload) {
		t.Fatalf("retry payload mismatch: err=%v body=%q", err, gotBody)
	}

	// 2. ForbidOverwrite 冲突映射为 ErrAlreadyExists
	if err := store.Put(ctx, "youthlite-backup/r1/retry-key", []byte("overwrite"), PutOptions{ForbidOverwrite: true}); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("expected ErrAlreadyExists on duplicate forbid-overwrite put, got %v", err)
	}

	// 3. 403 权限不足映射为 ErrAccessDenied
	if err := store.Put(ctx, "youthlite-backup/r1/denied-key", payload, PutOptions{}); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied on 403, got %v", err)
	}

	// 4. 下载 CRC64 校验失败映射为 ErrCorruptObject
	getCorruptCRC.Store(true)
	if _, err := store.Get(ctx, "youthlite-backup/r1/retry-key"); !errors.Is(err, ErrCorruptObject) {
		t.Fatalf("expected ErrCorruptObject on CRC64 mismatch, got %v", err)
	}
	getCorruptCRC.Store(false)

	// 5. 请求超时映射为 ErrTimeout
	slowMode.Store(true)
	tCtx, cancel := context.WithTimeout(ctx, 80*time.Millisecond)
	defer cancel()
	if _, err := store.Get(tCtx, "youthlite-backup/r1/retry-key"); !errors.Is(err, ErrTimeout) {
		t.Fatalf("expected ErrTimeout on slow response, got %v", err)
	}
}

type localOSSTestFile struct {
	Region          string `json:"region"`
	Endpoint        string `json:"endpoint"`
	Bucket          string `json:"bucket"`
	AccessKeyID     string `json:"accessKeyId"`
	AccessKeySecret string `json:"accessKeySecret"`
	TestPrefix      string `json:"testPrefix"`
}

func loadLiveOSSConfig(t *testing.T) *localOSSTestFile {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("..", "..", "..", ".dev", "oss-test.local.json"))
	if err != nil {
		t.Skip("cannot locate .dev/oss-test.local.json")
	}
	raw, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		t.Skipf("live OSS test config %s not found; skipping live OSS tests", p)
	}
	if err != nil {
		t.Fatalf("read %s failed: %v", p, err)
	}
	var cfg localOSSTestFile
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("parse %s failed: %v", p, err)
	}
	if cfg.Region == "" || cfg.Bucket == "" || cfg.AccessKeyID == "" || cfg.AccessKeySecret == "" {
		t.Skip("incomplete .dev/oss-test.local.json; skipping live OSS tests")
	}
	if cfg.TestPrefix == "" {
		cfg.TestPrefix = "youthlite-backup-test"
	}
	return &cfg
}

func TestStep26LiveOSSIntegration(t *testing.T) {
	liveCfg := loadLiveOSSConfig(t)
	ctx := context.Background()

	randBuf := make([]byte, 4)
	_, _ = rand.Read(randBuf)
	runPrefix := fmt.Sprintf("%s/p26-%s-%s", strings.Trim(liveCfg.TestPrefix, "/"), time.Now().UTC().Format("20060102T150405Z"), hex.EncodeToString(randBuf))

	store, err := NewOSSStore(OSSConfig{
		Region:           liveCfg.Region,
		Endpoint:         liveCfg.Endpoint,
		Bucket:           liveCfg.Bucket,
		AccessKeyID:      liveCfg.AccessKeyID,
		AccessKeySecret:  liveCfg.AccessKeySecret,
		KeyPrefix:        runPrefix,
		RetryMaxAttempts: 3,
		ConnectTimeout:   10 * time.Second,
		ReadWriteTimeout: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewOSSStore failed: %v", err)
	}

	// 无论测试通过或失败，退出前彻底清理本次私有测试前缀下创建的所有云端对象
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		items, listErr := store.List(cleanCtx, "")
		if listErr != nil {
			t.Logf("cleanup list failed: %v", listErr)
			return
		}
		for _, item := range items {
			if delErr := store.Delete(cleanCtx, item.Key); delErr != nil {
				t.Logf("cleanup delete %s failed: %v", item.Key, delErr)
			}
		}
		remaining, _ := store.List(cleanCtx, "")
		t.Logf("CLEANUP run_prefix=%s deleted=%d remaining=%d", runPrefix, len(items), len(remaining))
	})

	// 1. 基础连通性检查
	if err := store.CheckConnection(ctx, ""); err != nil {
		ex, exErr := store.Exists(ctx, "youthlite-backup/probe-nonexistent")
		t.Fatalf("CheckConnection failed: %v (diagnostic HeadObject exists=%v err=%v)", err, ex, exErr)
	}

	// 2. 并发同名防覆盖写入验证（验证 Bucket 已关闭版本控制且 x-oss-forbid-overwrite 真实生效）
	const workers = 6
	raceKey := "youthlite-backup/concurrency-probe/same-object.bin"
	var wg sync.WaitGroup
	var okCount, existsCount atomic.Int32
	var otherErrs []error
	var errMu sync.Mutex
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		body := []byte(fmt.Sprintf("concurrent-writer-%d-%s", i, strings.Repeat("X", 1024)))
		go func(payload []byte) {
			defer wg.Done()
			err := store.Put(ctx, raceKey, payload, PutOptions{ForbidOverwrite: true})
			switch {
			case err == nil:
				okCount.Add(1)
			case errors.Is(err, ErrAlreadyExists):
				existsCount.Add(1)
			default:
				errMu.Lock()
				otherErrs = append(otherErrs, err)
				errMu.Unlock()
			}
		}(body)
	}
	wg.Wait()
	if len(otherErrs) > 0 {
		t.Fatalf("unexpected concurrent put errors: %v", otherErrs)
	}
	if okCount.Load() != 1 || existsCount.Load() != workers-1 {
		t.Fatalf("x-oss-forbid-overwrite check failed: ok=%d alreadyExists=%d (want 1 and %d; ensure bucket versioning is OFF)",
			okCount.Load(), existsCount.Load(), workers-1)
	}
	t.Logf("METRIC_LIVE_CONCURRENT_PUT workers=%d winner=%d rejected_409=%d", workers, okCount.Load(), existsCount.Load())

	// 验证 Exists / Stat / Get / Delete
	exists, err := store.Exists(ctx, raceKey)
	if err != nil || !exists {
		t.Fatalf("Exists failed: exists=%v err=%v", exists, err)
	}
	meta, err := store.Stat(ctx, raceKey)
	if err != nil || meta.Size < 1024 {
		t.Fatalf("Stat failed: meta=%+v err=%v", meta, err)
	}
	if err := store.Delete(ctx, raceKey); err != nil {
		t.Fatalf("Delete raceKey failed: %v", err)
	}
	if existsAfter, err := store.Exists(ctx, raceKey); err != nil || existsAfter {
		t.Fatalf("expected raceKey deleted, got exists=%v err=%v", existsAfter, err)
	}

	// 3. 权限不足验证（错误 AK/SK、越权前缀、以及正式前缀禁止删除）
	badCredStore, err := NewOSSStore(OSSConfig{
		Region:           liveCfg.Region,
		Endpoint:         liveCfg.Endpoint,
		Bucket:           liveCfg.Bucket,
		AccessKeyID:      "dummy-invalid-test-ak",
		AccessKeySecret:  "dummy-invalid-test-sk",
		KeyPrefix:        runPrefix,
		RetryMaxAttempts: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := badCredStore.CheckConnection(ctx, ""); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied for invalid credentials, got %v", err)
	}

	outsideStore, err := NewOSSStore(OSSConfig{
		Region:           liveCfg.Region,
		Endpoint:         liveCfg.Endpoint,
		Bucket:           liveCfg.Bucket,
		AccessKeyID:      liveCfg.AccessKeyID,
		AccessKeySecret:  liveCfg.AccessKeySecret,
		KeyPrefix:        "unauthorized-prefix-probe",
		RetryMaxAttempts: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := outsideStore.Put(ctx, "probe.txt", []byte("blocked"), PutOptions{}); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied outside RAM prefix, got %v", err)
	}

	// 验证正式前缀 youthlite-backup/* 无删除权限（不创建任何正式对象，直接对不存在路径探测 DeleteObject 权限）
	prodStore, err := NewOSSStore(OSSConfig{
		Region:           liveCfg.Region,
		Endpoint:         liveCfg.Endpoint,
		Bucket:           liveCfg.Bucket,
		AccessKeyID:      liveCfg.AccessKeyID,
		AccessKeySecret:  liveCfg.AccessKeySecret,
		KeyPrefix:        "",
		RetryMaxAttempts: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := prodStore.Delete(ctx, "youthlite-backup/ram-delete-probe-nonexistent"); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("expected RAM policy to forbid DeleteObject on production prefix youthlite-backup/*, got %v", err)
	}
	t.Log("METRIC_LIVE_RAM_GUARD bad_creds=403 outside_prefix=403 prod_delete=403")

	// 4. 真实网络超时检测（1ms 截止时间必触发 ErrTimeout）
	timeoutCtx, timeoutCancel := context.WithTimeout(ctx, 1*time.Millisecond)
	defer timeoutCancel()
	if _, err := store.List(timeoutCtx, ""); !errors.Is(err, ErrTimeout) {
		t.Fatalf("expected ErrTimeout on 1ms context deadline, got %v", err)
	}

	// 5. 在真实阿里云 OSS 上跑通全链路加密增量备份、中断不可见、明文扫描、跨设备去重与脱离原仓库完整恢复
	root := t.TempDir()
	passphrase := "LiveOSSBackupPass#2026"
	vaultCfg, masterKey, recoveryKey, err := InitCloudVault(ctx, store, "repo-live-p26", passphrase, testFastKDF())
	if err != nil {
		t.Fatalf("InitCloudVault on real OSS failed: %v", err)
	}

	sharedLargePhoto := makeDeterministicBlob(26, 650*1024)
	wsWin := filepath.Join(root, "ws-win-live")
	populateSampleWorkspace(t, wsWin, sharedLargePhoto)

	winEngine, err := NewEngine(EngineOptions{
		WorkspaceDir: wsWin,
		RepoID:       vaultCfg.RepoID,
		DeviceID:     "win-live-p26",
		DeviceName:   "SECRET_LIVE_WIN_NAME",
		DeviceOS:     "windows",
		MasterKey:    masterKey,
		Store:        store,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 5a. 模拟上传中途中断：未完成的上传不得出现在云端可恢复快照列表中
	var putCount atomic.Int32
	store.BeforePut = func(key string, data []byte, opts PutOptions) error {
		if putCount.Add(1) == 4 {
			return errors.New("simulated network break mid-upload to OSS")
		}
		return nil
	}
	if _, err := winEngine.Backup(ctx, BackupOptions{Memo: "LIVE_SECRET_MEMO_1"}); err == nil {
		t.Fatal("expected mid-upload interruption to fail")
	}
	store.BeforePut = nil

	snapsIncomplete, err := ListSnapshots(ctx, store, vaultCfg.RepoID, masterKey)
	if err != nil {
		t.Fatalf("ListSnapshots after interrupted upload failed: %v", err)
	}
	if len(snapsIncomplete) != 0 {
		t.Fatalf("incomplete upload must not appear in restorable list, got %d", len(snapsIncomplete))
	}

	// 5b. 无本地新改动直接续传完成首次发布
	store.ResetStats()
	r1, err := winEngine.Backup(ctx, BackupOptions{Memo: "LIVE_SECRET_MEMO_1", LastLANSyncAt: 1798280000000})
	if err != nil {
		t.Fatalf("resume upload on real OSS failed: %v", err)
	}
	if !r1.ResumedPending || r1.Skipped || r1.FileCount != 10 {
		t.Fatalf("unexpected resumed live OSS result: %+v", r1)
	}
	t.Logf("METRIC_LIVE_OSS_R1_RESUME uploaded_files=%d uploaded_chunks=%d dedup_chunks=%d put_bytes=%d",
		r1.UploadedFiles, r1.UploadedChunks, r1.DeduplicatedChunks, store.Stats().PutBytes)

	// 5c. 扫描真实 OSS 上该仓库的全部对象，验证云端看不到任何明文索引、路径、设备名、备注或日记内容
	cloudItems, err := store.List(ctx, CloudRootPrefix+"/"+vaultCfg.RepoID+"/")
	if err != nil {
		t.Fatalf("List real OSS objects failed: %v", err)
	}
	forbiddenPlaintexts := []string{
		"SECRET_DIARY_ALPHA",
		"SECRET_LIVE_WIN_NAME",
		"LIVE_SECRET_MEMO_1",
		"2026年度记账",
		"photo-shared-large.png",
		"20261226000010-day0026.sy",
		"超市采购",
	}
	checkedObjects := 0
	for _, item := range cloudItems {
		if strings.HasSuffix(item.Key, "/config/vault.json") {
			continue
		}
		raw, err := store.Get(ctx, item.Key)
		if err != nil {
			t.Fatalf("Get %s for plaintext audit failed: %v", item.Key, err)
		}
		checkedObjects++
		for _, needle := range forbiddenPlaintexts {
			if bytes.Contains(raw, []byte(needle)) {
				t.Fatalf("SECURITY FAILURE: plaintext %q found in real OSS object %s", needle, item.Key)
			}
		}
	}
	t.Logf("METRIC_LIVE_PLAINTEXT_AUDIT checked_objects=%d leaks=0", checkedObjects)

	// 5d. 增量修改日记 + 账本（+12.50 -> 451.25）
	nb := "20260101000000-nb00001"
	avID := "20260101000001-av00001"
	diaryRel := nb + "/20260101000010-year001/20261201000010-mon0012/20261226000010-day0026.sy"
	time.Sleep(20 * time.Millisecond)
	writeTestFile(t, filepath.Join(wsWin, "data"), diaryRel,
		makeDocSY("20261226000010-day0026", "2026.12.26", "真实OSS增量更新后的正文", "assets/photo-shared-large.png", ""))
	writeTestFile(t, filepath.Join(wsWin, "data"), "storage/av/"+avID+".json", makeLedgerAV(avID, []ledgerEntry{
		{RowID: "row-1", Title: "超市采购", Type: "饮食", Amount: 100.50, Note: "日常", Date: 1798243200000, Flag: true},
		{RowID: "row-2", Title: "宽带续费", Type: "固定支出", Amount: 250.25, Note: "年付", Date: 1798243200000, Flag: false},
		{RowID: "row-3", Title: "书店购书", Type: "学习", Amount: 88.00, Note: "技术书", Date: 1798243200000, Flag: true},
		{RowID: "row-4", Title: "咖啡", Type: "饮食", Amount: 12.50, Note: "下午茶", Date: 1798246800000, Flag: true},
	}))
	store.ResetStats()
	r2, err := winEngine.Backup(ctx, BackupOptions{Memo: "真实OSS增量修改", FullCheck: true})
	if err != nil {
		t.Fatalf("incremental backup on real OSS failed: %v", err)
	}
	if r2.UploadedFiles != 2 || r2.UploadedChunks != 2 || r2.DeduplicatedChunks < 8 {
		t.Fatalf("unexpected live OSS incremental stats: %+v", r2)
	}
	t.Logf("METRIC_LIVE_OSS_R2_INC uploaded_files=%d uploaded_chunks=%d dedup_chunks=%d put_bytes=%d",
		r2.UploadedFiles, r2.UploadedChunks, r2.DeduplicatedChunks, store.Stats().PutBytes)

	// 5e. 第二台设备（模拟 Android）共享 650 KiB 大图上传至同一真实 OSS，验证跨设备去重
	wsAndroid := filepath.Join(root, "ws-android-live")
	writeTestFile(t, filepath.Join(wsAndroid, "data"), "assets/photo-shared-large.png", sharedLargePhoto)
	writeTestFile(t, filepath.Join(wsAndroid, "data"), nb+"/20261226000099-android.sy",
		makeDocSY("20261226000099-android", "手机端真实OSS测试页", "跨设备去重验证", "assets/photo-shared-large.png", ""))
	androidEngine, err := NewEngine(EngineOptions{
		WorkspaceDir: wsAndroid,
		RepoID:       vaultCfg.RepoID,
		DeviceID:     "android-live-p26",
		DeviceName:   "LiveAndroid",
		DeviceOS:     "android",
		MasterKey:    masterKey,
		Store:        store,
	})
	if err != nil {
		t.Fatal(err)
	}
	store.ResetStats()
	rAndroid, err := androidEngine.Backup(ctx, BackupOptions{Memo: "手机真实OSS备份"})
	if err != nil {
		t.Fatalf("android live OSS backup failed: %v", err)
	}
	if rAndroid.UploadedChunks != 1 || rAndroid.DeduplicatedChunks < 1 {
		t.Fatalf("expected live OSS cross-device dedup to upload only 1 chunk, got %+v", rAndroid)
	}
	t.Logf("METRIC_LIVE_OSS_ANDROID_DEDUP raw_size=%d uploaded_chunks=%d dedup_chunks=%d put_bytes=%d",
		rAndroid.TotalSize, rAndroid.UploadedChunks, rAndroid.DeduplicatedChunks, store.Stats().PutBytes)

	// 记录预期哈希后删除原工作空间，直接从真实阿里云 OSS 恢复并逐文件验证
	scopeR2, err := BuildScopeReport(filepath.Join(wsWin, "data"))
	if err != nil {
		t.Fatal(err)
	}
	wantWinHashes := map[string]string{}
	for _, entry := range scopeR2.Entries {
		if !entry.Included {
			continue
		}
		rel := strings.TrimPrefix(entry.Path, "/")
		b, err := os.ReadFile(filepath.Join(wsWin, "data", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		wantWinHashes[rel] = sha256Hex(b)
	}
	wantAndroidHashes := hashDirectoryFiles(t, filepath.Join(wsAndroid, "data"))
	_ = os.RemoveAll(wsWin)
	_ = os.RemoveAll(wsAndroid)

	restoredWin := filepath.Join(root, "restored-live-win")
	if _, err := RestoreWorkspace(ctx, RestoreOptions{
		Store:              store,
		RepoID:             vaultCfg.RepoID,
		DeviceID:           "win-live-p26",
		SnapshotID:         r2.SnapshotID,
		Passphrase:         passphrase,
		TargetWorkspaceDir: restoredWin,
	}); err != nil {
		t.Fatalf("RestoreWorkspace (Windows) from real OSS failed: %v", err)
	}
	gotWinHashes := hashDirectoryFiles(t, filepath.Join(restoredWin, "data"))
	if len(gotWinHashes) != len(wantWinHashes) {
		t.Fatalf("live OSS restored win file count mismatch: got=%d want=%d", len(gotWinHashes), len(wantWinHashes))
	}
	for rel, wantHash := range wantWinHashes {
		if gotWinHashes[rel] != wantHash {
			t.Fatalf("live OSS restored file %s hash mismatch", rel)
		}
	}
	avRaw, err := os.ReadFile(filepath.Join(restoredWin, "data", "storage", "av", avID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	rows, cols, views, sum := parseLedgerSumAndCounts(t, avRaw)
	if rows != 4 || cols != 6 || views != 3 || math.Abs(sum-451.25) > 1e-6 {
		t.Fatalf("live OSS restored ledger mismatch: rows=%d cols=%d views=%d sum=%.2f", rows, cols, views, sum)
	}
	if !IsLANIsolated(restoredWin) {
		t.Fatal("expected live OSS restored workspace to be LAN-isolated")
	}

	restoredAndroid := filepath.Join(root, "restored-live-android")
	if _, err := RestoreWorkspace(ctx, RestoreOptions{
		Store:              store,
		RepoID:             vaultCfg.RepoID,
		DeviceID:           "android-live-p26",
		SnapshotID:         rAndroid.SnapshotID,
		RecoveryKey:        recoveryKey,
		TargetWorkspaceDir: restoredAndroid,
	}); err != nil {
		t.Fatalf("RestoreWorkspace (Android via recovery key) from real OSS failed: %v", err)
	}
	gotAndroidHashes := hashDirectoryFiles(t, filepath.Join(restoredAndroid, "data"))
	for rel, wantHash := range wantAndroidHashes {
		if gotAndroidHashes[rel] != wantHash {
			t.Fatalf("live OSS restored android file %s hash mismatch", rel)
		}
	}
}
