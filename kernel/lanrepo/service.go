// SPDX-License-Identifier: AGPL-3.0-or-later

// Package lanrepo 为两个独立工作空间提供专用的加密对象存储。
package lanrepo

import (
	"bytes"
	"context"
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
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gofrs/flock"
	"golang.org/x/net/webdav"
)

const serverName = "youthlite.invalid"
const idleLease = 5 * time.Minute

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
	return serve(context.Background(), store, address, ready)
}

func serve(ctx context.Context, store, address string, ready func(string)) error {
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
	if ctx.Done() != nil {
		raw, e := os.ReadFile(filepath.Join(store, "pair.json"))
		if e == nil {
			p, parseErr := ParsePair(raw)
			if parseErr != nil || p.Token != id.Token || !bytes.Equal(p.Key, id.Key) || !bytes.Equal(p.Certificate, id.Certificate) {
				return errors.New("当前配对与本机仓库不一致，未覆盖原配对")
			}
		} else if !os.IsNotExist(e) {
			return e
		}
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
	// 已独占仓库且尚未接受请求，清理上次强退留下的 CreateTemp 文件。
	if err = cleanInterruptedUploads(dir); err != nil {
		return err
	}
	id.Address = ln.Addr().String()
	if err = save(filepath.Join(store, "pair.json"), id.Pair); err != nil {
		return err
	}
	srv := &http.Server{Handler: handler(dir, id.Token), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute,
		ReadTimeout: 3 * time.Minute, WriteTimeout: 3 * time.Minute, MaxHeaderBytes: 32768}
	// 关闭监听后，等待在途请求结束再释放仓库锁。
	stopped := make(chan struct{})
	cancelStop := context.AfterFunc(ctx, func() {
		defer close(stopped)
		timeout, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if srv.Shutdown(timeout) != nil {
			_ = srv.Close()
		}
	})
	defer func() {
		if !cancelStop() {
			<-stopped
		}
	}()
	ready(id.Address)
	return srv.Serve(tls.NewListener(ln, &tls.Config{MinVersion: tls.VersionTLS13,
		Certificates: []tls.Certificate{{Certificate: [][]byte{id.Certificate}, PrivateKey: key}}}))
}

func cleanInterruptedUploads(dir string) error {
	return filepath.WalkDir(dir, func(name string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		suffix, ok := strings.CutPrefix(entry.Name(), ".upload-")
		if !ok || !entry.Type().IsRegular() {
			return nil
		}
		n, err := strconv.ParseUint(suffix, 10, 32)
		if err != nil || strconv.FormatUint(n, 10) != suffix {
			return nil
		}
		rel, err := filepath.Rel(dir, name)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(filepath.ToSlash(rel), "main/siyuan/repo/") {
			return nil
		}
		return os.Remove(name)
	})
}

func diskFull(err error) bool {
	// Windows 的磁盘和文件句柄空间不足分别对应 112、39。
	return errors.Is(err, syscall.ENOSPC) || runtime.GOOS == "windows" &&
		(errors.Is(err, syscall.Errno(112)) || errors.Is(err, syscall.Errno(39)))
}

func writeFailure(w http.ResponseWriter, err error, fallback int) {
	if diskFull(err) {
		fallback = http.StatusInsufficientStorage
	}
	w.WriteHeader(fallback)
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
		remaining := idleLease - time.Since(last)
		if active == 0 && remaining <= 0 {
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
				if active == 0 && owner != "" && r.Method == http.MethodPost {
					w.Header().Set("Retry-After", strconv.Itoa(int((remaining+time.Second-1)/time.Second)))
				}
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
				writeFailure(w, err, http.StatusConflict)
				return
			}
			defer os.Remove(f.Name())
			n, err := io.Copy(f, r.Body)
			if closeErr := f.Close(); err != nil || closeErr != nil || (r.ContentLength >= 0 && n != r.ContentLength) {
				writeFailure(w, errors.Join(err, closeErr), http.StatusBadRequest)
				return
			}
			if err = os.Rename(f.Name(), dest); err != nil {
				writeFailure(w, err, http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusCreated)
			return
		}
		dav.ServeHTTP(w, r)
	})
}
