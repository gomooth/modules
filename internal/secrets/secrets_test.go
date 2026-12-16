package secrets_test

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/secrets"
)

// testKey 造一把合法密钥：字节 seed 重复 32 次后的 base64（AES-256 密钥长度）。
func testKey(seed byte) string {
	return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{seed}, 32))
}

func TestEncryptDecryptRoundTrip(t *testing.T) {
	t.Cleanup(secrets.ResetForTest)
	require.NoError(t, secrets.Init(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))))
	c, err := secrets.Encrypt("p&q<r>")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(c, "enc:v1:"))
	got, err := secrets.Decrypt(c)
	require.NoError(t, err)
	assert.Equal(t, "p&q<r>", got)
}

func TestInitRejectsInvalidKey(t *testing.T) {
	t.Cleanup(secrets.ResetForTest)
	assert.Error(t, secrets.Init("short"))
	assert.NoError(t, secrets.Init(""))
	assert.False(t, secrets.Configured())
}

func TestEncryptWithoutKey(t *testing.T) {
	t.Cleanup(secrets.ResetForTest)
	_, err := secrets.Encrypt("x")
	assert.ErrorIs(t, err, secrets.ErrNotConfigured)
}

// TestDecryptRejectsForeignAndGarbage 用 A 密钥加密的密文，换成 B 密钥后解密必须
// 报错（GCM 认证失败，不得吐出明文）；"enc:v1:!!!" 这样的垃圾输入同样报错。
func TestDecryptRejectsForeignAndGarbage(t *testing.T) {
	t.Cleanup(secrets.ResetForTest)
	require.NoError(t, secrets.Init(testKey(1)))
	c, err := secrets.Encrypt("sensitive payload")
	require.NoError(t, err)

	require.NoError(t, secrets.Init(testKey(2)))
	_, err = secrets.Decrypt(c)
	assert.Error(t, err, "B 密钥不得解开 A 密钥加密的密文")

	_, err = secrets.Decrypt("enc:v1:!!!")
	assert.Error(t, err, "非法 base64 的密文必须报错")
}

// TestInitRejectsNon32ByteKey base64 合法但解码后不足 32 字节（16 / 24 字节是
// AES-128 / AES-192 的合法密钥长度）或超长，一律拒绝——密钥长度钉死 AES-256。
func TestInitRejectsNon32ByteKey(t *testing.T) {
	t.Cleanup(secrets.ResetForTest)
	for _, n := range []int{16, 24, 31, 33} {
		assert.Error(t, secrets.Init(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, n))),
			"解码后 %d 字节的密钥应被拒绝", n)
	}
}

// TestInitStateTransitions Init 的状态语义：空串 = 不启用（已配置的密钥随之
// 清空，而非保持原状）；非法密钥报错且不动既有状态——启动期注入失败时，
// 已注入的密钥不会被一把坏密钥清掉。
func TestInitStateTransitions(t *testing.T) {
	t.Cleanup(secrets.ResetForTest)
	require.NoError(t, secrets.Init(testKey(3)))
	c, err := secrets.Encrypt("payload")
	require.NoError(t, err)

	assert.Error(t, secrets.Init("short"))
	assert.True(t, secrets.Configured(), "非法密钥报错后既有密钥应保持")

	require.NoError(t, secrets.Init(""))
	assert.False(t, secrets.Configured(), "空串 = 不启用")
	_, err = secrets.Decrypt(c)
	assert.ErrorIs(t, err, secrets.ErrNotConfigured)
}

// TestEncryptUsesFreshNonce 每次加密生成新的随机 nonce：同一明文连加密两次，
// 密文必须不同（GCM 下同一密钥复用 nonce 会彻底破坏机密性），且两份密文
// 都能解回原文。
func TestEncryptUsesFreshNonce(t *testing.T) {
	t.Cleanup(secrets.ResetForTest)
	require.NoError(t, secrets.Init(testKey(4)))

	c1, err := secrets.Encrypt("same plaintext")
	require.NoError(t, err)
	c2, err := secrets.Encrypt("same plaintext")
	require.NoError(t, err)

	assert.NotEqual(t, c1, c2, "同一明文的两次加密必须使用不同的 nonce")
	for _, c := range []string{c1, c2} {
		got, err := secrets.Decrypt(c)
		require.NoError(t, err)
		assert.Equal(t, "same plaintext", got)
	}
}

// TestEncryptDecryptEmptyPlaintext 空串是合法明文（边界）：往返得到空串而非报错。
func TestEncryptDecryptEmptyPlaintext(t *testing.T) {
	t.Cleanup(secrets.ResetForTest)
	require.NoError(t, secrets.Init(testKey(5)))

	c, err := secrets.Encrypt("")
	require.NoError(t, err)

	got, err := secrets.Decrypt(c)
	require.NoError(t, err)
	assert.Empty(t, got)
}

// TestDecryptRejectsMalformed 密文形态校验：缺 enc:v1: 前缀、版本号不符、负载
// 为空或短于 nonce+tag 的输入一律报错，不得 panic。
func TestDecryptRejectsMalformed(t *testing.T) {
	t.Cleanup(secrets.ResetForTest)
	require.NoError(t, secrets.Init(testKey(6)))
	c, err := secrets.Encrypt("payload")
	require.NoError(t, err)
	body := strings.TrimPrefix(c, "enc:v1:")

	for _, tc := range []struct{ name, in string }{
		{"空串", ""},
		{"缺前缀", body},
		{"版本号不符", "enc:v2:" + body},
		{"负载为空", "enc:v1:"},
		{"短于 nonce+tag", "enc:v1:" + base64.StdEncoding.EncodeToString(make([]byte, 12+16-1))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := secrets.Decrypt(tc.in)

			assert.Error(t, err)
		})
	}
}

// TestNotConfigured 未配置密钥（ResetForTest 之后）：Configured 为 false，
// Encrypt 与 Decrypt 均返回 ErrNotConfigured——凭证不静默明文落库。
func TestNotConfigured(t *testing.T) {
	t.Cleanup(secrets.ResetForTest)
	require.NoError(t, secrets.Init(testKey(7)))

	secrets.ResetForTest()

	assert.False(t, secrets.Configured())
	_, err := secrets.Encrypt("x")
	assert.ErrorIs(t, err, secrets.ErrNotConfigured)
	_, err = secrets.Decrypt("enc:v1:AAAA")
	assert.ErrorIs(t, err, secrets.ErrNotConfigured)
}
