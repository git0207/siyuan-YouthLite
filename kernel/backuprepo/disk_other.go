// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !windows && !unix && !linux && !android && !darwin

package backuprepo

import "math"

// AvailableDiskBytes 其他平台占位实现。
func AvailableDiskBytes(_ string) (uint64, error) {
	return math.MaxUint64, nil
}
