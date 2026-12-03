package helper

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSignCanonicalIncludesNonce 签名规范串携带 nonce（字典排序拼接自动涵盖）：
// Global 表含 nonce 键、SignedText 含 nonce 值。
func TestSignCanonicalIncludesNonce(t *testing.T) {
	result := Sign("app-1", "secret-1", "1733360000", "nonce-abc-123",
		"/v1/demo", map[string]string{"k": "v"}, `{"x":1}`)

	require.NotNil(t, result)
	assert.Equal(t, "nonce-abc-123", result.Global["nonce"])
	assert.True(t, strings.Contains(result.SignedText, "nonce-abc-123"),
		"签名规范串应包含 nonce 值，实际 %q", result.SignedText)

	// nonce 变化 → 签名输出变化（防重放的密码学前提）
	other := Sign("app-1", "secret-1", "1733360000", "nonce-xyz-999",
		"/v1/demo", map[string]string{"k": "v"}, `{"x":1}`)
	assert.NotEqual(t, result.Signature, other.Signature, "不同 nonce 应产出不同签名")
}

// TestMaskSecretBoundary 掩码边界表驱动：长于 4 位=尾 4 位可见；4 位及
// 以内全掩（短密钥连尾都不露）；空串同样全掩（空密钥防 ReplaceAll 退化
// 的守卫前提）。
func TestMaskSecretBoundary(t *testing.T) {
	cases := []struct {
		name   string
		secret string
		want   string
	}{
		{"长密钥尾4可见", "longsecret12345678", "****5678"},
		{"五位数临界", "12345", "****2345"},
		{"四位全掩", "xy9z", "****"},
		{"一位全掩", "x", "****"},
		{"空串全掩", "", "****"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, MaskSecret(c.secret))
		})
	}
}

// TestMaskSecretReplacesEveryOccurrence 掩码替换需覆盖串中多次出现的
// 密钥（服务层 ReplaceAll 的前提：密钥恰在请求参数里重复出现时一并掩掉）。
func TestMaskSecretReplacesEveryOccurrence(t *testing.T) {
	secret := "repeat-secret-1"
	s := "a&" + secret + "&b&" + secret + "&c"
	masked := strings.ReplaceAll(s, secret, MaskSecret(secret))
	assert.NotContains(t, masked, secret, "多次出现应全部被掩码替换")
	assert.Equal(t, 2, strings.Count(masked, "****"))
}
