// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build unix || linux || android || darwin

package backuprepo

import (
	"path/filepath"

	"golang.org/x/sys/unix"
)

// AvailableDiskBytes 返回 Unix / Android / macOS 目标卷当前非特权用户可用的剩余字节数。
func AvailableDiskBytes(dir string) (uint64, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return 0, err
	}
	var stat unix.Statfs_t
	if err := unix.Statfs(abs, &stat); err != nil {
		return 0, err
	}
	return stat.Bavail * uint64(stat.Bsize), nil
}
