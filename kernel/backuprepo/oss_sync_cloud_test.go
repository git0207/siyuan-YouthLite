// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package backuprepo

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/siyuan-note/dejavu/cloud"
)

// noDeleteStore 模拟生产 RAM 最小权限策略：允许 List/Get/Put/Exists，严格拒绝一切 DeleteObject。
type noDeleteStore struct {
	ObjectStore
	deleteCalls atomic.Int32
}

func (s *noDeleteStore) Delete(ctx context.Context, key string) error {
	s.deleteCalls.Add(1)
	return fmt.Errorf("%w: DeleteObject forbidden on production prefix", ErrAccessDenied)
}

func TestStep30OSSSyncCloudCASNoDeleteAndZeroPlaintext(t *testing.T) {
	rawStore, err := NewLocalDirStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := &noDeleteStore{ObjectStore: rawStore}
	masterKey := make([]byte, MasterKeySize)
	if _, err := rand.Read(masterKey); err != nil {
		t.Fatal(err)
	}
	repoID := "repo-sync-30"
	ctx := context.Background()

	c1, err := NewOSSSyncCloud(OSSSyncCloudOptions{
		Store:     store,
		RepoID:    repoID,
		RepoPath:  t.TempDir(),
		DeviceID:  "win-device-a",
		MasterKey: masterKey,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 首次读取不存在返回 ErrCloudObjectNotFound
	if _, _, _, err := c1.DownloadObjectIfChanged("refs/latest", ""); !errors.Is(err, cloud.ErrCloudObjectNotFound) {
		t.Fatalf("expected ErrCloudObjectNotFound on empty repo, got %v", err)
	}

	// 2. 6 协程并发抢占初始 seq=1：必须 1 胜 5 败（cloud.ErrCloudObjectChanged），零覆盖
	idxA := strings.Repeat("a", 40)
	var wg sync.WaitGroup
	var wins, conflicts atomic.Int32
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			id := fmt.Sprintf("%040x", worker+1)
			_, putErr := c1.UploadBytesIfUnchanged("refs/latest", []byte(id), "", false)
			switch {
			case putErr == nil:
				wins.Add(1)
			case errors.Is(putErr, cloud.ErrCloudObjectChanged):
				conflicts.Add(1)
			default:
				t.Errorf("worker %d unexpected err: %v", worker, putErr)
			}
		}(i)
	}
	wg.Wait()
	if wins.Load() != 1 || conflicts.Load() != 5 {
		t.Fatalf("expected 1 winner and 5 CAS conflicts, got wins=%d conflicts=%d", wins.Load(), conflicts.Load())
	}

	// 3. 顺序推进到 seq=2，验证旧 ETag 提交被拒绝，快速探测仅发 1 次 HEAD
	_, etag1, unchanged, err := c1.DownloadObjectIfChanged("refs/latest", "")
	if err != nil || unchanged || etag1 != "seq:0000000001" {
		t.Fatalf("unexpected seq 1 read: etag=%q unchanged=%v err=%v", etag1, unchanged, err)
	}
	if _, _, unchanged2, err := c1.DownloadObjectIfChanged("refs/latest", etag1); err != nil || !unchanged2 {
		t.Fatalf("expected unchanged=true for matching etag1, got unchanged=%v err=%v", unchanged2, err)
	}
	if _, err := c1.UploadBytesIfUnchanged("refs/latest", []byte(idxA), etag1, true); err != nil {
		t.Fatalf("expected seq 2 commit to succeed, got %v", err)
	}
	if _, err := c1.UploadBytesIfUnchanged("refs/latest", []byte(strings.Repeat("b", 40)), etag1, true); !errors.Is(err, cloud.ErrCloudObjectChanged) {
		t.Fatalf("expected stale etag commit to fail with ErrCloudObjectChanged, got %v", err)
	}

	rawStore.ResetStats()
	rSeq, hasUpd, err := c1.HasRemoteUpdate(ctx, 2)
	if err != nil || hasUpd || rSeq != 2 {
		t.Fatalf("expected unchanged remote at seq=2, got rSeq=%d hasUpd=%v err=%v", rSeq, hasUpd, err)
	}
	if st := rawStore.Stats(); st.ExistsCount != 1 || st.ListCount != 0 || st.GetCount != 0 {
		t.Fatalf("expected HasRemoteUpdate fast-path to use exactly 1 Exists, got %+v", st)
	}

	// 4. 验证 lock-sync 加锁与无 DeleteObject 墓碑释放
	lockPayload := []byte(`{"deviceID":"win-device-a","time":1798300000000,"leaseID":"lease-secret-30"}`)
	if _, err := c1.UploadBytes("lock-sync", lockPayload, true); err != nil {
		t.Fatalf("upload lock-sync failed: %v", err)
	}
	gotLock, err := c1.DownloadObject("lock-sync")
	if err != nil || !bytes.Equal(gotLock, lockPayload) {
		t.Fatalf("download lock-sync mismatch: %q %v", gotLock, err)
	}
	if err := c1.RemoveObject("lock-sync"); err != nil {
		t.Fatalf("release lock-sync without DeleteObject failed: %v", err)
	}
	if _, err := c1.DownloadObject("lock-sync"); !errors.Is(err, cloud.ErrCloudObjectNotFound) {
		t.Fatalf("expected released lock-sync to return ErrCloudObjectNotFound, got %v", err)
	}
	if store.deleteCalls.Load() != 0 {
		t.Fatalf("expected zero DeleteObject calls, got %d", store.deleteCalls.Load())
	}

	// 5. 零明文泄露审计：检查原始对象存储中的所有字节，不能出现明文索引 ID、设备名或租约字段
	if _, err := c1.UploadBytes("indexes/"+idxA, []byte(`{"memo":"敏感私密同步备注","deviceName":"MySecretPC"}`), false); err != nil {
		t.Fatal(err)
	}
	items, err := rawStore.List(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	forbidden := []string{"win-device-a", "lease-secret-30", "敏感私密同步备注", "MySecretPC", idxA}
	for _, item := range items {
		raw, err := rawStore.Get(ctx, item.Key)
		if err != nil {
			t.Fatal(err)
		}
		for _, needle := range forbidden {
			if bytes.Contains(raw, []byte(needle)) {
				t.Fatalf("plaintext leak detected in cloud object %s: contains %q", item.Key, needle)
			}
		}
	}
}
