// SPDX-License-Identifier: AGPL-3.0-or-later

package model

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/siyuan-note/siyuan/kernel/backuprepo"
)

type interruptedChunkStore struct {
	backuprepo.ObjectStore
	attempts atomic.Int32
	heads    atomic.Int32
	offline  atomic.Bool
}

func (s *interruptedChunkStore) Put(ctx context.Context, key string, data []byte, opts backuprepo.PutOptions) error {
	if strings.Contains(key, "/sync/heads/") {
		s.heads.Add(1)
	}
	if strings.Contains(key, "/sync/objects/") {
		if !opts.ForbidOverwrite {
			return fmt.Errorf("unexpected overwrite")
		}
		n := s.attempts.Add(1)
		if s.offline.Load() || n == 1 || n == 120 {
			return backuprepo.ErrTimeout
		}
		if n == 45 {
			if err := s.ObjectStore.Put(ctx, key, data, opts); err != nil {
				return err
			}
			return backuprepo.ErrTimeout
		}
	}
	return s.ObjectStore.Put(ctx, key, data, opts)
}

func TestOSSInterruptedBatch(t *testing.T) {
	resetCloudBackupTestState(t)
	raw, err := backuprepo.NewLocalDirStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := &interruptedChunkStore{ObjectStore: raw}
	pc := OSSSyncOptions{Store: store, RepoID: "repo-batch", MasterKey: make([]byte, 32), DeviceID: "pc", DeviceName: "PC", DeviceOS: "windows", WorkspaceDir: t.TempDir(), SkipLiveRefresh: true}
	phone := pc
	phone.WorkspaceDir, phone.DeviceID, phone.DeviceOS = t.TempDir(), "mobile", "android"
	syncDevice := func(device OSSSyncOptions) {
		t.Helper()
		if _, err := SyncOSSWorkspaceCore(t.Context(), device); err != nil {
			t.Fatal(err)
		}
	}
	const count = 377
	for i := 0; i < count; i++ {
		writeModelTestFile(t, filepath.Join(pc.WorkspaceDir, "data"), fmt.Sprintf("assets/%d.txt", i), []byte(fmt.Sprintf("record %d", i)))
	}
	syncDevice(pc)
	if store.attempts.Load() < count+3 || store.heads.Load() != 1 {
		t.Fatalf("puts=%d heads=%d", store.attempts.Load(), store.heads.Load())
	}
	syncDevice(phone)
	for i := 0; i < count; i++ {
		got, err := os.ReadFile(filepath.Join(phone.WorkspaceDir, "data", "assets", fmt.Sprintf("%d.txt", i)))
		if err != nil || string(got) != fmt.Sprintf("record %d", i) {
			t.Fatalf("file %d: %v", i, err)
		}
	}
	store.offline.Store(true)
	writeModelTestFile(t, filepath.Join(phone.WorkspaceDir, "data"), "assets/new.txt", []byte("mobile"))
	heads := store.heads.Load()
	if _, err := SyncOSSWorkspaceCore(t.Context(), phone); err == nil || store.heads.Load() != heads {
		t.Fatalf("failed upload published head, error=%v", err)
	}
	store.offline.Store(false)
	syncDevice(phone)
	syncDevice(pc)
	got, err := os.ReadFile(filepath.Join(pc.WorkspaceDir, "data", "assets", "new.txt"))
	if err != nil || string(got) != "mobile" {
		t.Fatalf("reverse sync failed: %v", err)
	}
}
