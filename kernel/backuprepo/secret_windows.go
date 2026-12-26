// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build windows

package backuprepo

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var dpapiEntropyBytes = []byte("youthlite-cloud-backup-dpapi-v1")

func makeDataBlob(b []byte) windows.DataBlob {
	if len(b) == 0 {
		return windows.DataBlob{}
	}
	return windows.DataBlob{
		Size: uint32(len(b)),
		Data: &b[0],
	}
}

// ProtectLocalSecret 使用当前 Windows 用户的 DPAPI（CryptProtectData）加密保护本机敏感凭据。
func ProtectLocalSecret(plaintext []byte) ([]byte, error) {
	if len(plaintext) == 0 {
		return nil, errors.New("cannot protect empty secret")
	}
	inBlob := makeDataBlob(plaintext)
	entropy := makeDataBlob(dpapiEntropyBytes)
	var outBlob windows.DataBlob
	if err := windows.CryptProtectData(&inBlob, nil, &entropy, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &outBlob); err != nil {
		return nil, fmt.Errorf("windows DPAPI protect failed: %w", err)
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(outBlob.Data)))

	out := make([]byte, outBlob.Size)
	copy(out, unsafe.Slice(outBlob.Data, outBlob.Size))
	return out, nil
}

// UnprotectLocalSecret 使用当前 Windows 用户的 DPAPI（CryptUnprotectData）解密本机受保护凭据。
func UnprotectLocalSecret(ciphertext []byte) ([]byte, error) {
	if len(ciphertext) == 0 {
		return nil, ErrCorruptObject
	}
	inBlob := makeDataBlob(ciphertext)
	entropy := makeDataBlob(dpapiEntropyBytes)
	var outBlob windows.DataBlob
	if err := windows.CryptUnprotectData(&inBlob, nil, &entropy, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &outBlob); err != nil {
		return nil, fmt.Errorf("%w: windows DPAPI unprotect failed: %v", ErrCorruptObject, err)
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(outBlob.Data)))

	out := make([]byte, outBlob.Size)
	copy(out, unsafe.Slice(outBlob.Data, outBlob.Size))
	return out, nil
}

// LocalSecretProtectionSupported 报告当前平台是否支持本机系统凭据加密存储。
func LocalSecretProtectionSupported() bool {
	return true
}
