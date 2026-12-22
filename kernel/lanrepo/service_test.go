// SPDX-License-Identifier: AGPL-3.0-or-later

package lanrepo

import (
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
