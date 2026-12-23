package middleware

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestSensitiveMaskTable 敏感键掩码边界表（先红后绿的边界锁）：掩码词族
// 覆盖常见别名（pwd/passphrase/privateKey/credential 等——曾经仅六词漏掩，
// 明文进 BodyDigest）；过掩方向=安全侧（passport 含 pass 也掩，注释与
// 本表共同声明该裁定）；常规键（monkey/keyboard/author）不误伤。
func TestSensitiveMaskTable(t *testing.T) {
	cases := []struct {
		key    string
		masked bool
	}{
		// 口令族
		{"pwd", true}, {"user_pwd", true}, {"PWD", true},
		{"pass", true}, {"password", true}, {"passwd", true},
		{"passphrase", true}, {"oldPassword", true}, {"new-password", true},
		// 凭证族
		{"secret", true}, {"token", true}, {"accessToken", true},
		{"refresh_token", true}, {"apikey", true}, {"api-key", true},
		{"accessKey", true}, {"authorization", true}, {"Authorization", true},
		{"credential", true}, {"credentials", true},
		{"privateKey", true}, {"private_key", true},
		{"kubeconfig", true},
		{"key", true},
		// 过掩安全侧（词族子串命中，注释声明）
		{"passport", true},
		// 常规键不误伤
		{"monkey", false}, {"keyboard", false}, {"author", false},
		{"remark", false}, {"data", false}, {"name", false},
		{"nickname", false}, {"createdTime", false},
	}
	for _, c := range cases {
		assert.Equal(t, c.masked, isSensitiveKey(c.key), "键 %q 掩码判定", c.key)
	}
}
