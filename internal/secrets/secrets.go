// Package secrets 平台级凭证加密（AES-256-GCM）：加密落库的敏感凭证（外部系统
// 令牌、连接凭据等）。密钥取配置 [app].encryption_key（值经变量引用 `${ENCRYPTION_KEY}` 从进程环境或
// `.env` 注入，见配置文档「变量引用」节），启动期由 bootstrap 经 Init 注入。
//
// 未配置密钥时 Encrypt / Decrypt 返回 ErrNotConfigured——凭证功能整体不可用，
// 绝不静默退化为明文落库。
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
)

// ErrNotConfigured 未配置加密密钥：尚未以合法密钥调用 Init（或 Init 传了空串，
// 或已被 ResetForTest 清空）。
var ErrNotConfigured = errors.New("secrets: encryption key not configured")

const (
	// prefix 密文版本前缀：enc:v1 = AES-256-GCM + 12 字节随机 nonce，
	// 其后为 base64(nonce+密文+认证 tag)。日后更换算法时递增版本号，
	// Decrypt 据此前缀分派
	prefix = "enc:v1:"

	// keyLen 密钥字节数（AES-256）；nonceLen GCM 标准 nonce 长度
	keyLen   = 32
	nonceLen = 12
)

// box 持有由密钥构造的 AEAD。
type box struct {
	aead cipher.AEAD
}

// state 包级加密态：Init 成功后非 nil，未配置（或 ResetForTest 之后）为 nil。
// 原子指针：Encrypt / Decrypt 在请求 goroutine 并发读，Init 仅启动期写。
var state atomic.Pointer[box]

// Init 注入加密密钥并启用凭证加密。空串 = 不启用；非空须为 32 字节随机数的
// base64（如 `openssl rand -base64 32` 的输出），否则报错且不改既有状态。
func Init(key string) error {
	if key == "" {
		state.Store(nil)
		return nil
	}

	raw, err := base64.StdEncoding.DecodeString(key)
	if err != nil {
		return fmt.Errorf("secrets: encryption key ([app].encryption_key) is not valid base64: %w", err)
	}
	if len(raw) != keyLen {
		return fmt.Errorf("secrets: encryption key ([app].encryption_key) must be %d random bytes in base64, got %d bytes", keyLen, len(raw))
	}

	block, err := aes.NewCipher(raw)
	if err != nil {
		return fmt.Errorf("secrets: build cipher failed: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return fmt.Errorf("secrets: build GCM failed: %w", err)
	}

	state.Store(&box{aead: aead})
	return nil
}

// Configured 是否已注入合法密钥（Init 成功之后、ResetForTest 之前）。
func Configured() bool {
	return state.Load() != nil
}

// Encrypt 加密明文，返回 enc:v1:<base64(nonce+密文+tag)>。未配置密钥返回
// ErrNotConfigured。每次加密生成新的随机 nonce——同一明文加密两次的密文不同。
func Encrypt(plaintext string) (string, error) {
	b := state.Load()
	if b == nil {
		return "", ErrNotConfigured
	}

	nonce := make([]byte, nonceLen)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("secrets: generate nonce failed: %w", err)
	}
	// nonce 作 dst 前缀：Seal 把密文与 tag 追加其后，得到 nonce+密文+tag
	return prefix + base64.StdEncoding.EncodeToString(b.aead.Seal(nonce, nonce, []byte(plaintext), nil)), nil
}

// Decrypt 解密 Encrypt 的产物。密文不是 enc:v1: 形态、base64 非法、长度不足
// 或密钥不匹配（认证失败）均报错；未配置密钥返回 ErrNotConfigured。
func Decrypt(ciphertext string) (string, error) {
	b := state.Load()
	if b == nil {
		return "", ErrNotConfigured
	}
	if !strings.HasPrefix(ciphertext, prefix) {
		return "", errors.New("secrets: invalid ciphertext: missing enc:v1: prefix")
	}

	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(ciphertext, prefix))
	if err != nil {
		return "", fmt.Errorf("secrets: invalid ciphertext: %w", err)
	}
	if len(raw) < nonceLen+b.aead.Overhead() {
		return "", errors.New("secrets: invalid ciphertext: too short")
	}

	nonce, body := raw[:nonceLen], raw[nonceLen:]
	plaintext, err := b.aead.Open(nil, nonce, body, nil)
	if err != nil {
		return "", fmt.Errorf("secrets: decrypt failed (ciphertext corrupted or key mismatch): %w", err)
	}
	return string(plaintext), nil
}

// ResetForTest 清空包级密钥态（测试专用：进程内复跑 / 跨用例重置——
// `go test -count=2` 与依赖「未配置」初始态的用例；生产代码禁止调用）。
func ResetForTest() {
	state.Store(nil)
}
