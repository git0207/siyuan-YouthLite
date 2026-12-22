// SPDX-License-Identifier: AGPL-3.0-or-later

// Package lanrepo 为两个独立工作空间提供专用的加密对象存储。
package lanrepo

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/flock"
	"golang.org/x/net/webdav"
)

const serverName = "youthlite.invalid"

type Pair struct {
	Address     string
	Certificate []byte
	Token       string
	Key         []byte
}

type identity struct {
	Pair
	Private []byte
}

func newIdentity() (identity, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return identity{}, err
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(now.UnixNano()), DNSNames: []string{serverName},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(3, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return identity{}, err
	}
	private, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return identity{}, err
	}
	p := Pair{Certificate: cert, Token: rand.Text(), Key: make([]byte, 32)}
	rand.Read(p.Key)
	return identity{Pair: p, Private: private}, nil
}

func privateAddress(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	ip := net.ParseIP(host)
	return err == nil && (ip.IsLoopback() || ip.IsPrivate())
}

func save(path string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".pair-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(raw)
	if closeErr := f.Close(); err != nil {
		return err
	} else if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

// Serve 只允许使用新目录或本服务已初始化的目录。配对材料永远在 DAV 根目录之外。
func Serve(store, address string, ready func(string)) error {
	if !privateAddress(address) {
		return errors.New("listen on a private or loopback IP address only")
	}
	if err := os.MkdirAll(store, 0700); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(store, "service.lock"))
	if ok, err := lock.TryLock(); err != nil || !ok {
		return errors.New("cannot lock LAN store")
	}
	defer lock.Unlock()
	path := filepath.Join(store, "identity.json")
	var id identity
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		files, e := os.ReadDir(store)
		if e != nil || len(files) != 1 {
			return errors.New("choose an empty, dedicated LAN store")
		}
		id, err = newIdentity()
		if err != nil {
			return err
		}
		if err = save(path, id); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if err = json.Unmarshal(raw, &id); err != nil {
		return err
	}
	if len(id.Token) < 24 || len(id.Key) != 32 {
		return errors.New("invalid LAN identity")
	}
	key, err := x509.ParseECPrivateKey(id.Private)
	if err != nil {
		return err
	}
	dir := filepath.Join(store, "objects")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	root, err := filepath.EvalSymlinks(store)
	if err != nil {
		return err
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || !strings.EqualFold(resolved, filepath.Join(root, "objects")) {
		return errors.New("invalid LAN object directory")
	}
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	defer ln.Close()
	id.Address = ln.Addr().String()
	if err = save(filepath.Join(store, "pair.json"), id.Pair); err != nil {
		return err
	}
	srv := &http.Server{Handler: handler(dir, id.Token), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute,
		ReadTimeout: 3 * time.Minute, WriteTimeout: 3 * time.Minute, MaxHeaderBytes: 32768}
	ready(id.Address)
	return srv.Serve(tls.NewListener(ln, &tls.Config{MinVersion: tls.VersionTLS13,
		Certificates: []tls.Certificate{{Certificate: [][]byte{id.Certificate}, PrivateKey: key}}}))
}

// 同步会话串行发布。进程意外退出时，空闲租约自动失效。
func handler(dir, token string) http.Handler {
	dav := &webdav.Handler{FileSystem: webdav.Dir(dir), LockSystem: webdav.NewMemLS()}
	var mu sync.Mutex
	var write sync.Mutex
	var owner string
	var last time.Time
	var active int
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !privateAddress(r.RemoteAddr) || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		session := r.Header.Get("X-Youth-Session")
		if len(session) < 24 || len(session) > 64 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		if active == 0 && time.Since(last) > 5*time.Minute {
			owner = ""
		}
		if r.URL.Path == "/session" {
			defer mu.Unlock()
			switch {
			case r.Method == http.MethodPost && owner == "":
				owner = session
				last = time.Now()
			case r.Method == http.MethodDelete && owner == session && active == 0:
				owner = ""
			default:
				w.WriteHeader(http.StatusLocked)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if owner != session {
			mu.Unlock()
			w.WriteHeader(http.StatusLocked)
			return
		}
		active++
		mu.Unlock()
		defer func() { mu.Lock(); active--; last = time.Now(); mu.Unlock() }()
		switch r.Method {
		case "GET", "HEAD", "PROPFIND", "OPTIONS":
		case "PUT", "DELETE", "MKCOL":
			// 同一轮可能有多个分块同时创建相同的父目录，避免 DAV 返回 423。
			write.Lock()
			defer write.Unlock()
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if strings.ContainsAny(r.URL.Path, "\\:") || strings.Contains(r.URL.Path, "..") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if (r.Method == http.MethodDelete || r.Method == http.MethodPut) && !strings.HasPrefix(path.Clean(r.URL.Path), "/main/siyuan/repo/") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Method == http.MethodPut {
			// 完整收到对象后才替换仓库文件，断线时保留旧的 latest 引用。
			name := filepath.FromSlash(strings.TrimPrefix(r.URL.Path, "/"))
			if !filepath.IsLocal(name) {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			dest := filepath.Join(dir, name)
			f, err := os.CreateTemp(filepath.Dir(dest), ".upload-*")
			if err != nil {
				w.WriteHeader(http.StatusConflict)
				return
			}
			defer os.Remove(f.Name())
			n, err := io.Copy(f, r.Body)
			if closeErr := f.Close(); err != nil || closeErr != nil || (r.ContentLength >= 0 && n != r.ContentLength) {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if err = os.Rename(f.Name(), dest); err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusCreated)
			return
		}
		dav.ServeHTTP(w, r)
	})
}
