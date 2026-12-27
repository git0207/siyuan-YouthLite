// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package backuprepo

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"errors"
	"fmt"
	"hash/crc64"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aliyun/alibabacloud-oss-go-sdk-v2/oss"
	"github.com/aliyun/alibabacloud-oss-go-sdk-v2/oss/credentials"
)

// OSSConfig 配置阿里云 OSS Go SDK V2 存储后端。
// AccessKeyID 与 AccessKeySecret 仅存在于运行时内存，绝不写入日志、错误文本或持久化备份内容。
type OSSConfig struct {
	Region               string
	Endpoint             string
	Bucket               string
	AccessKeyID          string
	AccessKeySecret      string
	SecurityToken        string
	KeyPrefix            string // 可选远程隔离前缀（如私有测试前缀 "youthlite-backup-test/run-xxx"），生产默认空
	ServerSideEncryption string // 默认 "AES256"（OSS 托管加密）
	RetryMaxAttempts     int    // 默认 3
	ConnectTimeout       time.Duration
	ReadWriteTimeout     time.Duration
	HTTPClient           *http.Client // 可选，供单元测试或自定义传输使用
	UsePathStyle         bool         // 仅本地 HTTP 模拟测试使用；生产使用 OSS 虚拟主机样式
	AllowInsecureHTTP    bool         // 仅本地 httptest 模拟测试允许；生产强制 HTTPS
}

// OSSStore 使用阿里云官方 OSS Go SDK V2 实现 ObjectStore 接口。
type OSSStore struct {
	client    *oss.Client
	bucket    string
	keyPrefix string
	sse       string

	mu    sync.Mutex
	stats StoreStats

	// 测试可注入钩子，用于模拟中途网络中断或未完成上传场景。
	BeforePut func(key string, data []byte, opts PutOptions) error
	BeforeGet func(key string) error
}

var crc64ECMATable = crc64.MakeTable(crc64.ECMA)

// NewOSSStore 校验配置并初始化阿里云 OSS Go SDK V2 客户端。
func NewOSSStore(cfg OSSConfig) (*OSSStore, error) {
	region := strings.TrimSpace(cfg.Region)
	endpoint := strings.TrimSpace(cfg.Endpoint)
	bucket := strings.TrimSpace(cfg.Bucket)
	ak := strings.TrimSpace(cfg.AccessKeyID)
	sk := strings.TrimSpace(cfg.AccessKeySecret)
	if region == "" {
		return nil, errors.New("oss region is required")
	}
	if bucket == "" {
		return nil, errors.New("oss bucket is required")
	}
	if ak == "" || sk == "" {
		return nil, fmt.Errorf("%w: oss credentials are required", ErrAccessDenied)
	}

	disableSSL := false
	if endpoint != "" {
		lower := strings.ToLower(endpoint)
		switch {
		case strings.HasPrefix(lower, "https://"):
			disableSSL = false
		case strings.HasPrefix(lower, "http://"):
			if !cfg.AllowInsecureHTTP {
				return nil, errors.New("oss endpoint must use HTTPS")
			}
			disableSSL = true
		default:
			endpoint = "https://" + endpoint
		}
	}

	keyPrefix := strings.Trim(strings.TrimSpace(cfg.KeyPrefix), "/")
	if keyPrefix != "" {
		if err := ValidateCloudKey(keyPrefix); err != nil {
			return nil, fmt.Errorf("invalid oss keyPrefix: %w", err)
		}
	}

	retryAttempts := cfg.RetryMaxAttempts
	if retryAttempts <= 0 {
		retryAttempts = 3
	}
	connectTimeout := cfg.ConnectTimeout
	if connectTimeout <= 0 {
		connectTimeout = 10 * time.Second
	}
	rwTimeout := cfg.ReadWriteTimeout
	if rwTimeout <= 0 {
		rwTimeout = 30 * time.Second
	}
	sse := strings.TrimSpace(cfg.ServerSideEncryption)
	if sse == "" {
		sse = "AES256"
	}

	var credProvider credentials.CredentialsProvider
	if cfg.SecurityToken != "" {
		credProvider = credentials.NewStaticCredentialsProvider(ak, sk, cfg.SecurityToken)
	} else {
		credProvider = credentials.NewStaticCredentialsProvider(ak, sk)
	}

	sdkCfg := oss.LoadDefaultConfig().
		WithCredentialsProvider(credProvider).
		WithRegion(region).
		WithRetryMaxAttempts(retryAttempts).
		WithConnectTimeout(connectTimeout).
		WithReadWriteTimeout(rwTimeout).
		WithDisableSSL(disableSSL).
		WithUsePathStyle(cfg.UsePathStyle)
	if endpoint != "" {
		sdkCfg = sdkCfg.WithEndpoint(endpoint)
	}
	if cfg.HTTPClient != nil {
		sdkCfg = sdkCfg.WithHttpClient(cfg.HTTPClient)
	}

	return &OSSStore{
		client:    oss.NewClient(sdkCfg),
		bucket:    bucket,
		keyPrefix: keyPrefix,
		sse:       sse,
	}, nil
}

// Stats 返回累计 OSS 请求和传输字节统计快照。
func (s *OSSStore) Stats() StoreStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

// ResetStats 清零统计计数器。
func (s *OSSStore) ResetStats() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stats = StoreStats{}
}

// RemoteKey 返回映射前缀后的完整 OSS 对象键（供校验与清理使用）。
func (s *OSSStore) RemoteKey(key string) (string, error) {
	if err := ValidateCloudKey(key); err != nil {
		return "", err
	}
	if s.keyPrefix == "" {
		return key, nil
	}
	return s.keyPrefix + "/" + key, nil
}

func (s *OSSStore) remotePrefix(prefix string) (string, error) {
	if err := ValidateCloudPrefix(prefix); err != nil {
		return "", err
	}
	if s.keyPrefix == "" {
		return prefix, nil
	}
	if prefix == "" {
		return s.keyPrefix + "/", nil
	}
	return s.keyPrefix + "/" + prefix, nil
}

func (s *OSSStore) stripPrefix(remoteKey string) (string, bool) {
	if s.keyPrefix == "" {
		return remoteKey, true
	}
	p := s.keyPrefix + "/"
	if !strings.HasPrefix(remoteKey, p) {
		return "", false
	}
	return strings.TrimPrefix(remoteKey, p), true
}

func (s *OSSStore) Exists(ctx context.Context, key string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, classifyOSSError("Exists", key, err)
	}
	remoteKey, err := s.RemoteKey(key)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	s.stats.ExistsCount++
	s.mu.Unlock()

	_, err = s.client.HeadObject(ctx, &oss.HeadObjectRequest{
		Bucket: oss.Ptr(s.bucket),
		Key:    oss.Ptr(remoteKey),
	})
	if err == nil {
		return true, nil
	}
	mapped := classifyOSSError("Exists", key, err)
	if errors.Is(mapped, ErrNotFound) {
		return false, nil
	}
	return false, mapped
}

func (s *OSSStore) Stat(ctx context.Context, key string) (ObjectMeta, error) {
	if err := ctx.Err(); err != nil {
		return ObjectMeta{}, classifyOSSError("Stat", key, err)
	}
	remoteKey, err := s.RemoteKey(key)
	if err != nil {
		return ObjectMeta{}, err
	}
	s.mu.Lock()
	s.stats.StatCount++
	s.mu.Unlock()

	res, err := s.client.HeadObject(ctx, &oss.HeadObjectRequest{
		Bucket: oss.Ptr(s.bucket),
		Key:    oss.Ptr(remoteKey),
	})
	if err != nil {
		return ObjectMeta{}, classifyOSSError("Stat", key, err)
	}
	return ObjectMeta{Key: key, Size: res.ContentLength}, nil
}

func (s *OSSStore) Put(ctx context.Context, key string, data []byte, opts PutOptions) error {
	if err := ctx.Err(); err != nil {
		return classifyOSSError("Put", key, err)
	}
	remoteKey, err := s.RemoteKey(key)
	if err != nil {
		return err
	}
	if s.BeforePut != nil {
		if err := s.BeforePut(key, data, opts); err != nil {
			return err
		}
	}

	md5Sum := md5.Sum(data)
	contentMD5 := base64.StdEncoding.EncodeToString(md5Sum[:])
	req := &oss.PutObjectRequest{
		Bucket:        oss.Ptr(s.bucket),
		Key:           oss.Ptr(remoteKey),
		Body:          bytes.NewReader(data),
		ContentLength: oss.Ptr(int64(len(data))),
		ContentMD5:    oss.Ptr(contentMD5),
		ContentType:   oss.Ptr("application/octet-stream"),
	}
	if s.sse != "" {
		req.ServerSideEncryption = oss.Ptr(s.sse)
	}
	if opts.ForbidOverwrite {
		req.ForbidOverwrite = oss.Ptr("true")
	}

	res, err := s.client.PutObject(ctx, req)
	if err != nil {
		return classifyOSSError("Put", key, err)
	}
	// 核对 OSS 返回的 ECMA-182 CRC64 校验值，确保上传内容与本地一致。
	if res != nil && res.HashCRC64 != nil && *res.HashCRC64 != "" {
		localCRC := strconv.FormatUint(crc64.Checksum(data, crc64ECMATable), 10)
		if *res.HashCRC64 != localCRC {
			return fmt.Errorf("%w: upload crc64 mismatch for %s (remote=%s local=%s)", ErrCorruptObject, key, *res.HashCRC64, localCRC)
		}
	}

	s.mu.Lock()
	s.stats.PutCount++
	s.stats.PutBytes += int64(len(data))
	s.mu.Unlock()
	return nil
}

func (s *OSSStore) Get(ctx context.Context, key string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, classifyOSSError("Get", key, err)
	}
	remoteKey, err := s.RemoteKey(key)
	if err != nil {
		return nil, err
	}
	if s.BeforeGet != nil {
		if err := s.BeforeGet(key); err != nil {
			return nil, err
		}
	}

	res, err := s.client.GetObject(ctx, &oss.GetObjectRequest{
		Bucket: oss.Ptr(s.bucket),
		Key:    oss.Ptr(remoteKey),
	})
	if err != nil {
		return nil, classifyOSSError("Get", key, err)
	}
	defer res.Body.Close()

	data, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, classifyOSSError("Get", key, err)
	}
	if res.ContentLength >= 0 && int64(len(data)) != res.ContentLength {
		return nil, fmt.Errorf("%w: download length mismatch for %s (got=%d want=%d)", ErrCorruptObject, key, len(data), res.ContentLength)
	}
	if res.HashCRC64 != nil && *res.HashCRC64 != "" {
		localCRC := strconv.FormatUint(crc64.Checksum(data, crc64ECMATable), 10)
		if *res.HashCRC64 != localCRC {
			return nil, fmt.Errorf("%w: download crc64 mismatch for %s (remote=%s local=%s)", ErrCorruptObject, key, *res.HashCRC64, localCRC)
		}
	}

	s.mu.Lock()
	s.stats.GetCount++
	s.stats.GetBytes += int64(len(data))
	s.mu.Unlock()
	return data, nil
}

// ListVaultIDs 只枚举仓库一级目录并检查配置，避免扫描全部加密分块。
func (s *OSSStore) ListVaultIDs(ctx context.Context) ([]string, error) {
	prefix, err := s.remotePrefix(CloudRootPrefix + "/")
	if err != nil {
		return nil, err
	}
	p := s.client.NewListObjectsV2Paginator(&oss.ListObjectsV2Request{
		Bucket: oss.Ptr(s.bucket), Prefix: oss.Ptr(prefix), Delimiter: oss.Ptr("/"),
	})
	var ids []string
	for p.HasNext() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return nil, classifyOSSError("List", prefix, err)
		}
		for _, dir := range page.CommonPrefixes {
			if dir.Prefix == nil {
				continue
			}
			id := strings.TrimSuffix(strings.TrimPrefix(*dir.Prefix, prefix), "/")
			key, err := VaultConfigKey(id)
			if err != nil {
				continue
			}
			ok, err := s.Exists(ctx, key)
			if err != nil {
				return nil, err
			}
			if ok {
				ids = append(ids, id)
			}
		}
	}
	return ids, nil
}

func (s *OSSStore) List(ctx context.Context, prefix string) ([]ObjectMeta, error) {
	if err := ctx.Err(); err != nil {
		return nil, classifyOSSError("List", prefix, err)
	}
	remotePref, err := s.remotePrefix(prefix)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.stats.ListCount++
	s.mu.Unlock()

	p := s.client.NewListObjectsV2Paginator(&oss.ListObjectsV2Request{
		Bucket: oss.Ptr(s.bucket),
		Prefix: oss.Ptr(remotePref),
	})
	var out []ObjectMeta
	for p.HasNext() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return nil, classifyOSSError("List", prefix, err)
		}
		for _, obj := range page.Contents {
			if obj.Key == nil {
				continue
			}
			logicalKey, ok := s.stripPrefix(*obj.Key)
			if !ok || logicalKey == "" || strings.HasSuffix(logicalKey, "/") {
				continue
			}
			out = append(out, ObjectMeta{Key: logicalKey, Size: obj.Size})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (s *OSSStore) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return classifyOSSError("Delete", key, err)
	}
	remoteKey, err := s.RemoteKey(key)
	if err != nil {
		return err
	}
	_, err = s.client.DeleteObject(ctx, &oss.DeleteObjectRequest{
		Bucket: oss.Ptr(s.bucket),
		Key:    oss.Ptr(remoteKey),
	})
	if err != nil {
		mapped := classifyOSSError("Delete", key, err)
		if errors.Is(mapped, ErrNotFound) {
			return nil
		}
		return mapped
	}
	s.mu.Lock()
	s.stats.DeleteCount++
	s.mu.Unlock()
	return nil
}

// CheckConnection 通过列举受限前缀验证凭据、Bucket 和网络连通性，不写入也不删除任何对象。
func (s *OSSStore) CheckConnection(ctx context.Context, prefix string) error {
	remotePref, err := s.remotePrefix(prefix)
	if err != nil {
		return err
	}
	_, err = s.client.ListObjectsV2(ctx, &oss.ListObjectsV2Request{
		Bucket:  oss.Ptr(s.bucket),
		Prefix:  oss.Ptr(remotePref),
		MaxKeys: 1,
	})
	if err != nil {
		return classifyOSSError("CheckConnection", prefix, err)
	}
	return nil
}

func classifyOSSError(op, key string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: oss %s %s: %v", ErrTimeout, op, key, err)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Errorf("%w: oss %s %s: %v", ErrTimeout, op, key, err)
	}
	var serr *oss.ServiceError
	if errors.As(err, &serr) {
		code := serr.Code
		switch {
		case serr.StatusCode == http.StatusNotFound || code == "NoSuchKey":
			return fmt.Errorf("%w: oss %s %s (code=%s)", ErrNotFound, op, key, code)
		case serr.StatusCode == http.StatusConflict || code == "FileAlreadyExists":
			return fmt.Errorf("%w: oss %s %s (code=%s)", ErrAlreadyExists, op, key, code)
		case serr.StatusCode == http.StatusForbidden || code == "AccessDenied" || code == "InvalidAccessKeyId" || code == "SignatureDoesNotMatch" || code == "SecurityTokenExpired":
			return fmt.Errorf("%w: oss %s %s (status=%d code=%s ec=%s msg=%s)", ErrAccessDenied, op, key, serr.StatusCode, code, serr.EC, serr.Message)
		default:
			return fmt.Errorf("oss %s %s failed (status=%d code=%s reqID=%s): %s", op, key, serr.StatusCode, code, serr.RequestID, serr.Message)
		}
	}
	return fmt.Errorf("oss %s %s failed: %w", op, key, err)
}
