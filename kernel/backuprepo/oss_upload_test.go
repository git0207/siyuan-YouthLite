// SPDX-License-Identifier: AGPL-3.0-or-later

package backuprepo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

type interruptedStore struct {
	ObjectStore
	calls      int
	fail       error
	afterWrite bool
}

func (s *interruptedStore) Put(ctx context.Context, key string, data []byte, opts PutOptions) error {
	s.calls++
	if s.afterWrite {
		if err := s.ObjectStore.Put(ctx, key, data, opts); err != nil {
			return err
		}
		return s.fail
	}
	if s.calls == 1 {
		return s.fail
	}
	return s.ObjectStore.Put(ctx, key, data, opts)
}

func TestOSSChunkRecovery(t *testing.T) {
	timeout := error(ErrTimeout)
	if runtime.GOOS == "windows" {
		timeout = fmt.Errorf("PutObject: %w", os.NewSyscallError("wsarecv", syscall.Errno(10060)))
	}
	for _, tc := range []struct {
		name  string
		fail  error
		after bool
		calls int
	}{
		{"timeout", timeout, false, 2},
		{"lostAck", ErrTimeout, true, 2},
		{"denied", ErrAccessDenied, false, 1},
		{"corrupt", ErrCorruptObject, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := NewLocalDirStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			s := &interruptedStore{ObjectStore: raw, fail: tc.fail, afterWrite: tc.after}
			c, err := NewOSSSyncCloud(OSSSyncCloudOptions{Store: s, RepoID: "repo-test", RepoPath: t.TempDir(), MasterKey: make([]byte, 32)})
			if err != nil {
				t.Fatal(err)
			}
			key := "objects/ab/12345678901234567890123456789012345678"
			data := []byte("encrypted payload")
			_, err = c.UploadBytes(key, data, false)
			if s.calls != tc.calls {
				t.Fatalf("calls=%d, err=%v", s.calls, err)
			}
			if tc.calls == 1 {
				if !errors.Is(err, tc.fail) {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := c.DownloadObject(key)
			if err != nil || !bytes.Equal(data, got) {
				t.Fatalf("bytes mismatch: %v", err)
			}
		})
	}
}

func TestOSSUploadWindow(t *testing.T) {
	w := uploadWindow{limit: 3}
	for range 3 {
		if err := w.acquire(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if w.release(3, true, false) != 1 {
		t.Fatal("timeout did not reduce concurrency")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if err := w.acquire(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting worker: %v", err)
	}
	w.release(3, true, false)
	w.release(3, true, false)
	for i := 1; i <= 48; i++ {
		if err := w.acquire(t.Context()); err != nil {
			t.Fatal(err)
		}
		if limit := w.release(3, false, true); limit != min(3, 1+i/16) {
			t.Fatalf("success %d: limit=%d", i, limit)
		}
	}
}

func TestOSSChunkRetryScope(t *testing.T) {
	for _, tc := range []struct {
		key       string
		overwrite bool
	}{
		{"lock-sync", true},
		{"indexes/1234567890123456789012345678901234567890", false},
		{"objects/ab/12345678901234567890123456789012345678", true},
	} {
		s := &interruptedStore{fail: ErrTimeout}
		c, err := NewOSSSyncCloud(OSSSyncCloudOptions{Store: s, RepoID: "repo-test", RepoPath: t.TempDir(), MasterKey: make([]byte, 32)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = c.UploadBytes(tc.key, []byte("payload"), tc.overwrite); !errors.Is(err, ErrTimeout) || s.calls != 1 {
			t.Fatalf("unexpected retry for %s: calls=%d err=%v", tc.key, s.calls, err)
		}
	}
}

func TestOSSChunkCancelDuringBackoff(t *testing.T) {
	s := &interruptedStore{fail: ErrTimeout}
	c, err := NewOSSSyncCloud(OSSSyncCloudOptions{Store: s, RepoID: "repo-test", RepoPath: t.TempDir(), MasterKey: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	c.SetContext(ctx)
	_, err = c.UploadBytes("objects/ab/12345678901234567890123456789012345678", []byte("payload"), false)
	if !errors.Is(err, context.DeadlineExceeded) || s.calls != 1 || c.uploads.active != 0 {
		t.Fatalf("calls=%d active=%d: %v", s.calls, c.uploads.active, err)
	}
}

func TestOSSChunkSDKDisconnect(t *testing.T) {
	var calls atomic.Int32
	payload := []byte("encrypted test chunk")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Equal(got, payload) || r.Header.Get("x-oss-forbid-overwrite") != "true" {
			t.Error("unexpected PUT")
		}
		if calls.Add(1) == 1 {
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	store, err := NewOSSStore(OSSConfig{Region: "cn-test", Bucket: "test-only", Endpoint: server.URL, AccessKeyID: "local", AccessKeySecret: "local", RetryMaxAttempts: 1, UsePathStyle: true, AllowInsecureHTTP: true, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewOSSSyncCloud(OSSSyncCloudOptions{Store: store, RepoID: "repo-test", RepoPath: t.TempDir(), MasterKey: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.UploadBytes("objects/ab/12345678901234567890123456789012345678", payload, false); err != nil || calls.Load() != 2 {
		t.Fatalf("calls=%d: %v", calls.Load(), err)
	}
}
