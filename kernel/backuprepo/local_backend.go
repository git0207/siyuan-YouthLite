// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package backuprepo

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// StoreStats 记录模拟云端的请求次数和字节统计，用于验收增量与去重效果。
type StoreStats struct {
	ExistsCount int64
	StatCount   int64
	PutCount    int64
	PutBytes    int64
	GetCount    int64
	GetBytes    int64
	ListCount   int64
	DeleteCount int64
}

// LocalDirStore 使用本地目录模拟云端对象存储，提供原子写入、防覆盖语义、指标统计和故障注入钩子。
type LocalDirStore struct {
	root string

	mu    sync.Mutex
	stats StoreStats

	// 测试可注入的故障钩子，返回非 nil 错误时中断本次操作。
	BeforePut func(key string, data []byte, opts PutOptions) error
	BeforeGet func(key string) error
}

// NewLocalDirStore 创建一个基于本地目录的模拟云端存储。
func NewLocalDirStore(root string) (*LocalDirStore, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("local store root is empty")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(abs, 0755); err != nil {
		return nil, err
	}
	return &LocalDirStore{root: abs}, nil
}

// Root 返回本地模拟云端的绝对根目录。
func (s *LocalDirStore) Root() string {
	return s.root
}

// Stats 返回当前累计统计快照。
func (s *LocalDirStore) Stats() StoreStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

// ResetStats 清零请求和字节计数。
func (s *LocalDirStore) ResetStats() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stats = StoreStats{}
}

func (s *LocalDirStore) absPath(key string) (string, error) {
	if err := ValidateCloudKey(key); err != nil {
		return "", err
	}
	full := filepath.Join(s.root, filepath.FromSlash(key))
	rel, err := filepath.Rel(s.root, full)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("%w: path escapes root %q", ErrInvalidKey, key)
	}
	return full, nil
}

func (s *LocalDirStore) Exists(ctx context.Context, key string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	full, err := s.absPath(key)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	s.stats.ExistsCount++
	s.mu.Unlock()

	info, err := os.Stat(full)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return !info.IsDir(), nil
}

func (s *LocalDirStore) Stat(ctx context.Context, key string) (ObjectMeta, error) {
	if err := ctx.Err(); err != nil {
		return ObjectMeta{}, err
	}
	full, err := s.absPath(key)
	if err != nil {
		return ObjectMeta{}, err
	}
	s.mu.Lock()
	s.stats.StatCount++
	s.mu.Unlock()

	info, err := os.Stat(full)
	if errors.Is(err, os.ErrNotExist) {
		return ObjectMeta{}, fmt.Errorf("%w: %s", ErrNotFound, key)
	}
	if err != nil {
		return ObjectMeta{}, err
	}
	if info.IsDir() {
		return ObjectMeta{}, fmt.Errorf("%w: %s is directory", ErrNotFound, key)
	}
	return ObjectMeta{Key: key, Size: info.Size()}, nil
}

func (s *LocalDirStore) Put(ctx context.Context, key string, data []byte, opts PutOptions) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	full, err := s.absPath(key)
	if err != nil {
		return err
	}
	if s.BeforePut != nil {
		if err := s.BeforePut(key, data, opts); err != nil {
			return err
		}
	}
	dir := filepath.Dir(full)
	if err = os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	// 持锁保证 ForbidOverwrite 在并发写入下具有原子性，并避免半写入文件暴露。
	s.mu.Lock()
	defer s.mu.Unlock()

	if opts.ForbidOverwrite {
		if _, statErr := os.Stat(full); statErr == nil {
			return fmt.Errorf("%w: %s", ErrAlreadyExists, key)
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return statErr
		}
	}

	tmp, err := os.CreateTemp(dir, ".put-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if !opts.ForbidOverwrite {
		_ = os.Remove(full)
	}
	if err = os.Rename(tmpPath, full); err != nil {
		if opts.ForbidOverwrite {
			if _, statErr := os.Stat(full); statErr == nil {
				return fmt.Errorf("%w: %s", ErrAlreadyExists, key)
			}
		}
		return err
	}
	cleanup = false
	s.stats.PutCount++
	s.stats.PutBytes += int64(len(data))
	return nil
}

func (s *LocalDirStore) Get(ctx context.Context, key string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	full, err := s.absPath(key)
	if err != nil {
		return nil, err
	}
	if s.BeforeGet != nil {
		if err := s.BeforeGet(key); err != nil {
			return nil, err
		}
	}
	data, err := os.ReadFile(full)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, key)
	}
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.stats.GetCount++
	s.stats.GetBytes += int64(len(data))
	s.mu.Unlock()
	return data, nil
}

func (s *LocalDirStore) List(ctx context.Context, prefix string) ([]ObjectMeta, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := ValidateCloudPrefix(prefix); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.stats.ListCount++
	s.mu.Unlock()

	walkRoot := s.root
	if prefix != "" {
		walkRoot = filepath.Join(s.root, filepath.FromSlash(strings.TrimSuffix(prefix, "/")))
	}
	if _, err := os.Stat(walkRoot); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var out []ObjectMeta
	err := filepath.WalkDir(walkRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".put-") && strings.HasSuffix(d.Name(), ".tmp") {
			return nil
		}
		rel, err := filepath.Rel(s.root, p)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(rel)
		if prefix != "" && !strings.HasPrefix(key, prefix) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		out = append(out, ObjectMeta{Key: key, Size: info.Size()})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (s *LocalDirStore) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	full, err := s.absPath(key)
	if err != nil {
		return err
	}
	err = os.Remove(full)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.stats.DeleteCount++
	s.mu.Unlock()
	return nil
}
