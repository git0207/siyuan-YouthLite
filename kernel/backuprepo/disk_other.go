// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !windows

package backuprepo

import "math"

// AvailableDiskBytes 非 Windows 平台占位实现；Android/Linux 接入时按平台补齐 statfs。
func AvailableDiskBytes(_ string) (uint64, error) {
	return math.MaxUint64, nil
}
