// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !windows

package backuprepo

import "errors"

var ErrLocalSecretProtectionUnsupported = errors.New("local DPAPI secret protection is only supported on Windows")

func ProtectLocalSecret(_ []byte) ([]byte, error) {
	return nil, ErrLocalSecretProtectionUnsupported
}

func UnprotectLocalSecret(_ []byte) ([]byte, error) {
	return nil, ErrLocalSecretProtectionUnsupported
}

func LocalSecretProtectionSupported() bool {
	return false
}
