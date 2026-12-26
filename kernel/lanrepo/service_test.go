// SPDX-License-Identifier: AGPL-3.0-or-later

package lanrepo

import (
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"

	"github.com/siyuan-note/dejavu/cloud"
)

func TestPrivateListener(t *testing.T) {
	for _, addr := range []string{":19420", "0.0.0.0:19420", "[::]:19420", "203.0.113.1:80", "host.example:443"} {
		if privateAddress(addr) {
			t.Fatalf("unexpected listener %s", addr)
		}
	}
	if !privateAddress("192.168.1.2:19420") || !privateAddress("127.0.0.1:0") {
		t.Fatal("local address rejected")
	}
}

func TestAuthenticatedExclusiveStore(t *testing.T) {
	dir := t.TempDir()
	token, a, b := rand.Text(), rand.Text(), rand.Text()
	h := handler(dir, token)
	call := func(method, path, secret, session, body string, length int64, want int) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "192.168.1.15:45000"
		req.Header.Set("Authorization", "Bearer "+secret)
		req.Header.Set("X-Youth-Session", session)
		req.ContentLength = length
		out := httptest.NewRecorder()
		h.ServeHTTP(out, req)
		if method == "POST" && want == 423 && out.Header().Get("Retry-After") != "300" {
			t.Errorf("missing remaining lease: %v", out.Header())
		}
		if out.Code != want {
			t.Fatalf("%s %s: %d, want %d", method, path, out.Code, want)
		}
	}
	call("POST", "/session", "wrong", a, "", 0, 401)
	call("POST", "/session", token, a, "", 0, 204)
	call("POST", "/session", token, b, "", 0, 423)
	call("GET", "/latest", token, b, "", 0, 423)
	call("GET", "/../identity.json", token, a, "", 0, 400)
	call("DELETE", "/", token, a, "", 0, 403)
	if err := os.MkdirAll(filepath.Join(dir, "main/siyuan/repo"), 0700); err != nil {
		t.Fatal(err)
	}
	call("PUT", "/main/siyuan/repo/latest", token, a, "old", 3, 201)
	call("PUT", "/main/siyuan/repo/latest", token, a, "partial", 50, 400)
	raw, err := os.ReadFile(filepath.Join(dir, "main/siyuan/repo/latest"))
	if err != nil || string(raw) != "old" {
		t.Fatalf("lost prior object: %v", err)
	}
	call("DELETE", "/session", token, a, "", 0, 204)
	call("POST", "/session", token, b, "", 0, 204)
	call(http.MethodGet, "/main/siyuan/repo/latest", token, b, "", 0, 200)
}

func TestFullDiskKeepsLatest(t *testing.T) {
	dir := t.TempDir()
	const key = "/main/siyuan/repo/refs/latest"
	dest := filepath.Join(dir, key)
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	h := handler(dir, "test")
	request := func(method, path string, body io.Reader) int {
		req := httptest.NewRequest(method, path, body)
		req.RemoteAddr = "127.0.0.1:45000"
		req.Header.Set("Authorization", "Bearer test")
		req.Header.Set("X-Youth-Session", strings.Repeat("a", 32))
		out := httptest.NewRecorder()
		h.ServeHTTP(out, req)
		return out.Code
	}
	if request("POST", "/session", nil) != 204 {
		t.Fatal("session")
	}
	body := io.MultiReader(strings.NewReader("part"), iotest.ErrReader(&os.PathError{Op: "write", Path: dest, Err: syscall.ENOSPC}))
	if code := request("PUT", key, body); code != 507 {
		t.Errorf("disk full: got %d", code)
	}
	if raw, err := os.ReadFile(dest); err != nil || string(raw) != "old" {
		t.Fatal("lost latest", err)
	}
	if code := request("PUT", key, strings.NewReader("new")); code != 201 {
		t.Fatal(code)
	}
}

func TestInterruptedUploadsOnly(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "main", "siyuan", "repo")
	if err := os.MkdirAll(filepath.Join(repo, "objects", "ab"), 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.CreateTemp(filepath.Join(repo, "objects", "ab"), ".upload-*")
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	keep := []string{filepath.Join(dir, ".upload-42"), filepath.Join(repo, ".upload-notes"), filepath.Join(repo, ".upload-01"), filepath.Join(repo, ".upload-4294967296"), filepath.Join(repo, "latest")}
	for _, name := range keep {
		if err = os.WriteFile(name, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err = cleanInterruptedUploads(dir); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(f.Name()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orphan: %v", err)
	}
	for _, name := range keep {
		if data, e := os.ReadFile(name); e != nil || string(data) != "keep" {
			t.Fatalf("changed %s: %v", name, e)
		}
	}
}

func TestLANClientFailureMessages(t *testing.T) {
	id, err := newIdentity()
	if err != nil {
		t.Fatal(err)
	}
	key, err := x509.ParseECPrivateKey(id.Private)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ retry, want string }{
		{"127", "约 127 秒"}, {"", "空闲 5 分钟"}, {"99999", "空闲 5 分钟"}, {"full", "电脑端局域网同步仓库所在磁盘空间不足（507）"},
	} {
		t.Run(tc.retry, func(t *testing.T) {
			dir := t.TempDir()
			dav := handler(dir, id.Token)
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.retry != "full" {
					w.Header().Set("Retry-After", tc.retry)
					w.WriteHeader(http.StatusLocked)
					return
				}
				if r.Method == http.MethodPut {
					w.WriteHeader(http.StatusInsufficientStorage)
					return
				}
				dav.ServeHTTP(w, r)
			}))
			srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{id.Certificate}, PrivateKey: key}}}
			srv.StartTLS()
			defer srv.Close()
			id.Address = srv.Listener.Addr().String()
			pair := filepath.Join(t.TempDir(), "pair.json")
			if e := save(pair, id.Pair); e != nil {
				t.Fatal(e)
			}
			e := WithStore(pair, t.TempDir(), func(_ string, _ []byte, c cloud.Cloud) error {
				_, e := c.UploadBytes("refs/latest", []byte("new"), true)
				return e
			})
			if e == nil || !strings.Contains(e.Error(), tc.want) {
				t.Fatalf("want %s, got %v", tc.want, e)
			}
		})
	}
}
