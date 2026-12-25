// SPDX-License-Identifier: AGPL-3.0-or-later

package lanrepo

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/siyuan-note/dejavu/cloud"
	"github.com/studio-b12/gowebdav"
)

type transport struct {
	*http.Transport
	address, token, session string
}

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" || req.URL.Host != t.address {
		return nil, errors.New("refusing LAN redirect")
	}
	r := req.Clone(req.Context())
	r.Header.Set("Authorization", "Bearer "+t.token)
	r.Header.Set("X-Youth-Session", t.session)
	return t.Transport.RoundTrip(r)
}

func (t *transport) lease(method string) error {
	req, err := http.NewRequest(method, "https://"+t.address+"/session", nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Transport: t, Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("LAN session: %s", resp.Status)
	}
	return nil
}

// ParsePair 校验配对文件，返回其中的监听地址、证书和凭据。
func ParsePair(raw []byte) (Pair, error) {
	var p Pair
	if err := json.Unmarshal(raw, &p); err != nil {
		return Pair{}, err
	}
	if !privateAddress(p.Address) || len(p.Key) != 32 || len(p.Token) < 24 {
		return Pair{}, errors.New("invalid pairing file")
	}
	if _, err := x509.ParseCertificate(p.Certificate); err != nil {
		return Pair{}, err
	}
	return p, nil
}

// WithStore 固定配对证书，仓库数据密钥只用于客户端，不能作为 HTTP 认证信息发出。
func WithStore(pairPath, root string, run func(string, []byte, cloud.Cloud) error) (err error) {
	raw, err := os.ReadFile(pairPath)
	if err != nil {
		return err
	}
	p, err := ParsePair(raw)
	if err != nil {
		return err
	}
	cert, _ := x509.ParseCertificate(p.Certificate)
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	t := &transport{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: serverName, MinVersion: tls.VersionTLS13},
		TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: 30 * time.Second}, address: p.Address, token: p.Token, session: rand.Text()}
	defer t.CloseIdleConnections()
	if err = t.lease(http.MethodPost); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, t.lease(http.MethodDelete)) }()
	if err = os.MkdirAll(root, 0700); err != nil {
		return err
	}
	// 一个工作空间只允许绑定一个仓库。更换监听地址不改变配对身份。
	binding := filepath.Join(root, "binding")
	want := fmt.Sprintf("%x", sha256.Sum256(append(p.Certificate, p.Key...)))
	prev, err := os.ReadFile(binding)
	if os.IsNotExist(err) {
		if err = os.WriteFile(binding, []byte(want), 0600); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if string(prev) != want {
		return errors.New("workspace already bound to another LAN store")
	}
	path := filepath.Join(root, "repo")
	client := gowebdav.NewClient("https://"+p.Address, "", "")
	client.SetTransport(t)
	client.SetTimeout(3 * time.Minute)
	backend := cloud.NewWebDAV(&cloud.BaseCloud{Conf: &cloud.Conf{Dir: "main", RepoPath: path, AvailableSize: 1 << 50, WebDAV: &cloud.ConfWebDAV{ConcurrentReqs: 4}}}, client)
	return run(path, p.Key, backend)
}
