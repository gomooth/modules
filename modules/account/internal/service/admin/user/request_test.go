package user

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCreateRequestValidateRejectsUnknownGenre(t *testing.T) {
	in := &CreateRequest{Account: "u1", Password: "123456", Genres: []uint8{5}}
	err := in.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "角色")
}

func TestModifyRequestValidateRejectsUnknownGenre(t *testing.T) {
	in := &ModifyRequest{Account: "u1", State: 1, Genres: []uint8{0, 5}}
	require.Error(t, in.Validate())
}

func TestCreateRequestValidateAcceptsDuplicateGenres(t *testing.T) {
	in := &CreateRequest{Account: "u1", Password: "123456", Genres: []uint8{1, 1}}
	require.NoError(t, in.Validate(), "重复角色值是合法入参（由数据层按集合处理）")
}

func TestModifyRequestValidateRejectsScriptAvatar(t *testing.T) {
	in := &ModifyRequest{Account: "u1", AvatarURL: "javascript:alert(1)", Genres: []uint8{0}, State: 1}
	require.Error(t, in.Validate())
}

func TestCreateRequestValidateRejectsScriptAvatar(t *testing.T) {
	in := &CreateRequest{Account: "u1", Password: "123456", AvatarURL: "data:text/html,x", Genres: []uint8{0}}
	require.Error(t, in.Validate())
}

func TestValidateAvatarURL(t *testing.T) {
	// ok 含裸斜杠（只有 / 一个字符的站内路径）
	for _, ok := range []string{"", "/", "/static/a.png", "https://x.com/a.png?b=1&c=2"} {
		require.NoError(t, validateAvatarURL(ok), ok)
	}
	// bad 含 http(s) 地址片段里的控制字符：控制字符判断对 http(s) 分支同样生效
	for _, bad := range []string{"javascript:alert(1)", "data:text/html,x", "ftp://x.com/a", "https://", "static/a.png", "//x.com/a", "/\\evil.com/a.png", "/\t/evil.com/a.png", "/\n/evil.com/a.png", "https://x.com/a.png#\t"} {
		require.Error(t, validateAvatarURL(bad), bad)
	}
}

func TestValidateAvatarURLSchemeCaseInsensitive(t *testing.T) {
	require.NoError(t, validateAvatarURL("HTTPS://x.com/a.png"))
}
