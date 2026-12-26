// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package backuprepo

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/siyuan-note/dejavu/entity"
	"github.com/siyuan-note/encryption"
	"golang.org/x/crypto/argon2"
)

const (
	MasterKeySize = 32
	envelopeMagic = "YLBK1"
)

// KDFParams 描述 Argon2id 密码派生参数，与受保护的主密钥一同持久化。
type KDFParams struct {
	Algorithm string `json:"algorithm"`
	Time      uint32 `json:"time"`
	MemoryKiB uint32 `json:"memoryKiB"`
	Threads   uint8  `json:"threads"`
	Salt      string `json:"salt"` // base64
}

// VaultConfig 保存在云端 config/vault.json 中，不含任何明文主密钥或恢复密码。
type VaultConfig struct {
	Version            int       `json:"version"`
	RepoID             string    `json:"repoID"`
	CreatedAt          int64     `json:"createdAt"`
	UpdatedAt          int64     `json:"updatedAt"`
	KDF                KDFParams `json:"kdf"`
	WrappedMasterKey   string    `json:"wrappedMasterKey"`   // base64(nonce || AES-256-GCM(masterKey))
	MasterKeyCheckHash string    `json:"masterKeyCheckHash"` // hex(SHA-256("youthlite-backup:keycheck:" || repoID || masterKey))
}

// OfflineRecoveryBundle 是提供给用户离线妥善保存的恢复密钥文本格式，可在忘记恢复密码时独立还原主密钥。
type OfflineRecoveryBundle struct {
	Version   int    `json:"version"`
	RepoID    string `json:"repoID"`
	MasterKey string `json:"masterKey"` // base32 无填充编码，方便抄录/核对
	Checksum  string `json:"checksum"`  // 前 8 位 hex(SHA-256) 校验码
}

// DefaultKDFParams 返回面向个人桌面/移动设备的 Argon2id 参数。
func DefaultKDFParams() KDFParams {
	return KDFParams{
		Algorithm: "argon2id",
		Time:      3,
		MemoryKiB: 64 * 1024,
		Threads:   4,
	}
}

func randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

// NewRepoID 生成一个随机且 URL/路径安全的备份仓库唯一标识。
func NewRepoID() (string, error) {
	b, err := randomBytes(16)
	if err != nil {
		return "", err
	}
	return "repo-" + hex.EncodeToString(b), nil
}

// NewSnapshotID 生成带毫秒时间前缀的唯一快照 ID。
func NewSnapshotID(now time.Time) (string, error) {
	b, err := randomBytes(6)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s-%s", now.UTC().Format("20060102T150405.000Z"), hex.EncodeToString(b)), nil
}

func masterKeyCheckHash(repoID string, masterKey []byte) string {
	h := sha256.New()
	h.Write([]byte("youthlite-backup:v1:keycheck:"))
	h.Write([]byte(repoID))
	h.Write([]byte{0})
	h.Write(masterKey)
	return hex.EncodeToString(h.Sum(nil))
}

func deriveWrapKey(passphrase string, kdf KDFParams) ([]byte, error) {
	if passphrase == "" {
		return nil, fmt.Errorf("%w: empty passphrase", ErrInvalidCredentials)
	}
	if kdf.Algorithm != "argon2id" || kdf.Time == 0 || kdf.MemoryKiB < 8*1024 || kdf.Threads == 0 {
		return nil, fmt.Errorf("%w: unsupported kdf params", ErrCorruptObject)
	}
	salt, err := base64.StdEncoding.DecodeString(kdf.Salt)
	if err != nil || len(salt) < 16 {
		return nil, fmt.Errorf("%w: invalid kdf salt", ErrCorruptObject)
	}
	return argon2.IDKey([]byte(passphrase), salt, kdf.Time, kdf.MemoryKiB, kdf.Threads, MasterKeySize), nil
}

func sealAESGCM(key, plaintext, aad []byte) ([]byte, error) {
	if len(key) != MasterKeySize {
		return nil, fmt.Errorf("invalid AES-256 key length: %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce, err := randomBytes(gcm.NonceSize())
	if err != nil {
		return nil, err
	}
	ct := gcm.Seal(nil, nonce, plaintext, aad)
	out := make([]byte, 0, len(nonce)+len(ct))
	out = append(out, nonce...)
	out = append(out, ct...)
	return out, nil
}

func openAESGCM(key, ciphertext, aad []byte) ([]byte, error) {
	if len(key) != MasterKeySize {
		return nil, fmt.Errorf("invalid AES-256 key length: %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(ciphertext) < gcm.NonceSize()+gcm.Overhead() {
		return nil, ErrCorruptObject
	}
	nonce := ciphertext[:gcm.NonceSize()]
	body := ciphertext[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, body, aad)
	if err != nil {
		return nil, err
	}
	return plain, nil
}

// CreateVault 生成全新的 32 字节随机主密钥，使用恢复密码封装并返回 VaultConfig 与离线恢复密钥。
func CreateVault(repoID, passphrase string, kdf KDFParams) (*VaultConfig, []byte, string, error) {
	if !IsValidSafeID(repoID) {
		return nil, nil, "", fmt.Errorf("%w: repoID %q", ErrInvalidID, repoID)
	}
	if passphrase == "" {
		return nil, nil, "", fmt.Errorf("%w: passphrase required", ErrInvalidCredentials)
	}
	if kdf.Algorithm == "" {
		kdf = DefaultKDFParams()
	}
	salt, err := randomBytes(16)
	if err != nil {
		return nil, nil, "", err
	}
	kdf.Salt = base64.StdEncoding.EncodeToString(salt)

	masterKey, err := randomBytes(MasterKeySize)
	if err != nil {
		return nil, nil, "", err
	}
	wrapKey, err := deriveWrapKey(passphrase, kdf)
	if err != nil {
		return nil, nil, "", err
	}
	aad := []byte("youthlite-backup:v1:vault:" + repoID)
	wrapped, err := sealAESGCM(wrapKey, masterKey, aad)
	if err != nil {
		return nil, nil, "", err
	}
	now := time.Now().UnixMilli()
	cfg := &VaultConfig{
		Version:            FormatVersion,
		RepoID:             repoID,
		CreatedAt:          now,
		UpdatedAt:          now,
		KDF:                kdf,
		WrappedMasterKey:   base64.StdEncoding.EncodeToString(wrapped),
		MasterKeyCheckHash: masterKeyCheckHash(repoID, masterKey),
	}
	recoveryKey, err := FormatOfflineRecoveryKey(repoID, masterKey)
	if err != nil {
		return nil, nil, "", err
	}
	return cfg, masterKey, recoveryKey, nil
}

// UnlockWithPassphrase 使用恢复密码解封 VaultConfig，验证主密钥完整性后返回 32 字节主密钥。
func UnlockWithPassphrase(cfg *VaultConfig, passphrase string) ([]byte, error) {
	if cfg == nil || cfg.Version != FormatVersion || !IsValidSafeID(cfg.RepoID) {
		return nil, fmt.Errorf("%w: invalid vault config", ErrCorruptObject)
	}
	wrapKey, err := deriveWrapKey(passphrase, cfg.KDF)
	if err != nil {
		return nil, err
	}
	wrapped, err := base64.StdEncoding.DecodeString(cfg.WrappedMasterKey)
	if err != nil {
		return nil, fmt.Errorf("%w: decode wrapped master key", ErrCorruptObject)
	}
	aad := []byte("youthlite-backup:v1:vault:" + cfg.RepoID)
	masterKey, err := openAESGCM(wrapKey, wrapped, aad)
	if err != nil {
		return nil, ErrInvalidCredentials
	}
	if len(masterKey) != MasterKeySize || masterKeyCheckHash(cfg.RepoID, masterKey) != cfg.MasterKeyCheckHash {
		return nil, ErrInvalidCredentials
	}
	return masterKey, nil
}

// RewrapPassphrase 仅重封装主密钥以更换恢复密码，不改变主密钥，无需重传已加密对象。
func RewrapPassphrase(cfg *VaultConfig, oldPassphrase, newPassphrase string, kdf KDFParams) (*VaultConfig, error) {
	masterKey, err := UnlockWithPassphrase(cfg, oldPassphrase)
	if err != nil {
		return nil, err
	}
	if newPassphrase == "" {
		return nil, fmt.Errorf("%w: empty new passphrase", ErrInvalidCredentials)
	}
	if kdf.Algorithm == "" {
		kdf = DefaultKDFParams()
	}
	salt, err := randomBytes(16)
	if err != nil {
		return nil, err
	}
	kdf.Salt = base64.StdEncoding.EncodeToString(salt)
	wrapKey, err := deriveWrapKey(newPassphrase, kdf)
	if err != nil {
		return nil, err
	}
	aad := []byte("youthlite-backup:v1:vault:" + cfg.RepoID)
	wrapped, err := sealAESGCM(wrapKey, masterKey, aad)
	if err != nil {
		return nil, err
	}
	updated := *cfg
	updated.UpdatedAt = time.Now().UnixMilli()
	updated.KDF = kdf
	updated.WrappedMasterKey = base64.StdEncoding.EncodeToString(wrapped)
	return &updated, nil
}

var recoveryB32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// FormatOfflineRecoveryKey 生成带校验码的离线恢复密钥 JSON 文本。
func FormatOfflineRecoveryKey(repoID string, masterKey []byte) (string, error) {
	if !IsValidSafeID(repoID) || len(masterKey) != MasterKeySize {
		return "", errors.New("invalid recovery key inputs")
	}
	encoded := recoveryB32.EncodeToString(masterKey)
	check := masterKeyCheckHash(repoID, masterKey)[:16]
	bundle := OfflineRecoveryBundle{
		Version:   FormatVersion,
		RepoID:    repoID,
		MasterKey: encoded,
		Checksum:  check,
	}
	raw, err := json.Marshal(bundle)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// UnlockWithRecoveryKey 使用离线恢复密钥校验并还原主密钥，与 VaultConfig 绑定核验。
func UnlockWithRecoveryKey(cfg *VaultConfig, recoveryKeyText string) ([]byte, error) {
	if cfg == nil || cfg.Version != FormatVersion || !IsValidSafeID(cfg.RepoID) {
		return nil, fmt.Errorf("%w: invalid vault config", ErrCorruptObject)
	}
	var bundle OfflineRecoveryBundle
	if err := json.Unmarshal([]byte(strings.TrimSpace(recoveryKeyText)), &bundle); err != nil {
		return nil, ErrInvalidCredentials
	}
	if bundle.Version != FormatVersion || bundle.RepoID != cfg.RepoID {
		return nil, ErrInvalidCredentials
	}
	masterKey, err := recoveryB32.DecodeString(strings.TrimSpace(bundle.MasterKey))
	if err != nil || len(masterKey) != MasterKeySize {
		return nil, ErrInvalidCredentials
	}
	check := masterKeyCheckHash(cfg.RepoID, masterKey)
	if check != cfg.MasterKeyCheckHash || !strings.EqualFold(bundle.Checksum, check[:16]) {
		return nil, ErrInvalidCredentials
	}
	return masterKey, nil
}

var (
	zstdOnce    sync.Once
	zstdEnc     *zstd.Encoder
	zstdDec     *zstd.Decoder
	zstdInitErr error
)

func getZstd() (*zstd.Encoder, *zstd.Decoder, error) {
	zstdOnce.Do(func() {
		zstdEnc, zstdInitErr = zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault), zstd.WithEncoderCRC(false), zstd.WithWindowSize(512*1024))
		if zstdInitErr != nil {
			return
		}
		zstdDec, zstdInitErr = zstd.NewReader(nil, zstd.WithDecoderMaxMemory(2*1024*1024*1024))
	})
	return zstdEnc, zstdDec, zstdInitErr
}

// EncryptEnvelope 对索引或快照清单执行压缩 + AES-256-GCM 认证加密，AAD 绑定仓库、类型和对象 ID。
func EncryptEnvelope(masterKey []byte, repoID, kind, id string, plaintext []byte) ([]byte, error) {
	enc, _, err := getZstd()
	if err != nil {
		return nil, err
	}
	compressed := enc.EncodeAll(plaintext, nil)
	aad := []byte(fmt.Sprintf("%s:%s:%s:%s", envelopeMagic, repoID, kind, id))
	sealed, err := sealAESGCM(masterKey, compressed, aad)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(envelopeMagic)+len(sealed))
	out = append(out, []byte(envelopeMagic)...)
	out = append(out, sealed...)
	return out, nil
}

// DecryptEnvelope 校验头部与 AAD 后解密并解压索引或快照清单。
func DecryptEnvelope(masterKey []byte, repoID, kind, id string, ciphertext []byte) ([]byte, error) {
	if len(ciphertext) <= len(envelopeMagic) || string(ciphertext[:len(envelopeMagic)]) != envelopeMagic {
		return nil, fmt.Errorf("%w: invalid envelope header", ErrCorruptObject)
	}
	aad := []byte(fmt.Sprintf("%s:%s:%s:%s", envelopeMagic, repoID, kind, id))
	compressed, err := openAESGCM(masterKey, ciphertext[len(envelopeMagic):], aad)
	if err != nil {
		return nil, fmt.Errorf("%w: envelope auth failed", ErrCorruptObject)
	}
	_, dec, err := getZstd()
	if err != nil {
		return nil, err
	}
	plain, err := dec.DecodeAll(compressed, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: envelope decompress failed", ErrCorruptObject)
	}
	return plain, nil
}

// DecodeDejavuObject 解密并解压 Dejavu objects/ 目录下的原生加密对象（AES-256-GCM + zstd）。
func DecodeDejavuObject(masterKey, raw []byte) ([]byte, error) {
	if len(raw) < 28 {
		return nil, fmt.Errorf("%w: encrypted object too short", ErrCorruptObject)
	}
	compressed, err := encryption.AesDecrypt(raw, masterKey)
	if err != nil {
		return nil, fmt.Errorf("%w: object decrypt failed", ErrCorruptObject)
	}
	_, dec, err := getZstd()
	if err != nil {
		return nil, err
	}
	plain, err := dec.DecodeAll(compressed, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: object decompress failed", ErrCorruptObject)
	}
	return plain, nil
}

// VerifyFileObject 解密并校验 Dejavu 文件元数据对象及其路径安全性和 ID 绑定关系。
func VerifyFileObject(masterKey []byte, expectedID string, raw []byte) (*entity.File, error) {
	if !IsValidHex40(expectedID) {
		return nil, fmt.Errorf("%w: invalid file ID %q", ErrInvalidID, expectedID)
	}
	plain, err := DecodeDejavuObject(masterKey, raw)
	if err != nil {
		return nil, fmt.Errorf("%w: file %s: %v", ErrCorruptObject, expectedID, err)
	}
	var file entity.File
	if err = json.Unmarshal(plain, &file); err != nil {
		return nil, fmt.Errorf("%w: unmarshal file %s: %v", ErrCorruptObject, expectedID, err)
	}
	if file.ID != expectedID {
		return nil, fmt.Errorf("%w: file ID mismatch got=%s want=%s", ErrCorruptObject, file.ID, expectedID)
	}
	if !isSafeRestoreRelPath(file.Path) {
		return nil, fmt.Errorf("%w: unsafe restore path %q in file %s", ErrCorruptObject, file.Path, expectedID)
	}
	if file.Size < 0 || len(file.Chunks) == 0 {
		return nil, fmt.Errorf("%w: invalid file size/chunks in %s", ErrCorruptObject, expectedID)
	}
	legacyID := entity.NewFile(file.Path, file.Size, file.Updated).ID
	if file.ContentID() != expectedID && legacyID != expectedID {
		return nil, fmt.Errorf("%w: file record identity mismatch %s", ErrCorruptObject, expectedID)
	}
	for _, cid := range file.Chunks {
		if !IsValidHex40(cid) {
			return nil, fmt.Errorf("%w: invalid chunk ID %q in file %s", ErrCorruptObject, cid, expectedID)
		}
	}
	return &file, nil
}

// VerifyChunkObject 解密并校验 Dejavu 数据块对象的明文 SHA-1 与预期块 ID 一致，返回明文字节长度。
func VerifyChunkObject(masterKey []byte, expectedID string, raw []byte) (int64, error) {
	if !IsValidHex40(expectedID) {
		return 0, fmt.Errorf("%w: invalid chunk ID %q", ErrInvalidID, expectedID)
	}
	plain, err := DecodeDejavuObject(masterKey, raw)
	if err != nil {
		return 0, fmt.Errorf("%w: chunk %s: %v", ErrCorruptObject, expectedID, err)
	}
	sum := sha1.Sum(plain)
	actual := hex.EncodeToString(sum[:])
	if actual != expectedID {
		return 0, fmt.Errorf("%w: chunk hash mismatch got=%s want=%s", ErrCorruptObject, actual, expectedID)
	}
	return int64(len(plain)), nil
}

func isSafeRestoreRelPath(p string) bool {
	if p == "" || !strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\:\x00") {
		return false
	}
	cleaned := path.Clean(p)
	if cleaned != p || cleaned == "/" {
		return false
	}
	for _, seg := range strings.Split(strings.TrimPrefix(cleaned, "/"), "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
