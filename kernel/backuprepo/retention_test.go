package backuprepo

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestRetentionRules(t *testing.T) {
	now := time.Now()
	snaps := []*SnapshotManifest{
		{DeviceID: "pc", SnapshotID: "a", CreatedAt: now.UnixMilli()},
		{DeviceID: "phone", SnapshotID: "b", CreatedAt: now.AddDate(0, 0, -90).UnixMilli()},
		{DeviceID: "pc", SnapshotID: "c", CreatedAt: now.AddDate(0, 0, -2).UnixMilli()},
		{DeviceID: "pc", SnapshotID: "d", CreatedAt: now.AddDate(0, 0, -35).UnixMilli()},
	}
	for _, tc := range []struct{ days, count, want int }{{0, 0, 0}, {30, 0, 1}, {0, 1, 2}, {30, 3, 1}, {30, 1, 2}} {
		got := retentionTargets(snaps, RetentionPolicy{Days: tc.days, Count: tc.count}, now)
		if len(got) != tc.want || got["pc/a"] || got["phone/b"] {
			t.Fatal(tc, got)
		}
	}
}

func TestRetentionRestore(t *testing.T) {
	ctx := context.Background()
	store, err := NewLocalDirStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const repo = "repo-retention"
	_, key, _, err := InitCloudVault(ctx, store, repo, "MyStrongBackupPassphrase#2026", testFastKDF())
	if err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	populateSampleWorkspace(t, ws, makeDeterministicBlob(5, 100000))
	engine, err := NewEngine(EngineOptions{WorkspaceDir: ws, RepoID: repo, DeviceID: "pc", DeviceName: "pc", DeviceOS: "windows", MasterKey: key, Store: store})
	if err != nil {
		t.Fatal(err)
	}
	first, err := engine.Backup(ctx, BackupOptions{})
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(ws, "data"), "assets/add.png", []byte("additional data"))
	second, err := engine.Backup(ctx, BackupOptions{FullCheck: true})
	if err != nil {
		t.Fatal(err)
	}
	run := func(action, id string) (*RetentionReport, error) {
		return ManageRetention(ctx, store, repo, key, RetentionRequest{RepoID: repo, Action: action, Days: 30, Count: 1, DeviceID: "pc", SnapshotID: id})
	}
	before, err := run("inspect", "")
	if err != nil || before.HistoryBytes <= 0 || before.Snapshots != 2 {
		t.Fatal(before, err)
	}
	if _, err = run("delete", second.SnapshotID); err == nil {
		t.Fatal("deleted latest")
	}
	if _, err = run("auto", ""); err != nil {
		t.Fatal(err)
	}
	if intact, err := run("inspect", ""); err != nil || intact.Snapshots != 2 {
		t.Fatal("cleanup enabled by default", err)
	}
	indexKey, _ := CloudIndexKey(repo, second.IndexID)
	original, err := store.Get(ctx, indexKey)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Put(ctx, indexKey, []byte("corrupted"), PutOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = run("delete", first.SnapshotID); err == nil {
		t.Fatal("cleanup accepted corrupt latest index")
	}
	if err = store.Put(ctx, indexKey, original, PutOptions{}); err != nil {
		t.Fatal(err)
	}
	if intact, err := run("inspect", ""); err != nil || intact.Snapshots != 2 {
		t.Fatal("damaged retained snapshot", err)
	}
	if _, err = run("save", ""); err != nil {
		t.Fatal(err)
	}
	release, err := beginVaultUse(ctx, store, repo, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = run("delete", first.SnapshotID); err == nil {
		t.Fatal("concurrent cleanup")
	}
	release()
	if _, err = run("auto", ""); err != nil {
		t.Fatal(err)
	}
	after, err := run("inspect", "")
	if err != nil || after.Snapshots != 1 || after.Bytes >= before.Bytes || after.HistoryBytes != 0 {
		t.Fatal(after, err)
	}
	writeTestFile(t, filepath.Join(ws, "data"), "assets/next.png", []byte("another file"))
	third, err := engine.Backup(ctx, BackupOptions{FullCheck: true})
	if err != nil {
		t.Fatal(err)
	}
	if deleted, err := run("delete", second.SnapshotID); err != nil || deleted.Deleted != 1 {
		t.Fatal("manual deletion", err, deleted)
	}
	_, err = RestoreWorkspace(ctx, RestoreOptions{Store: store, RepoID: repo, DeviceID: "pc", SnapshotID: third.SnapshotID, MasterKey: key, TargetWorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
}
