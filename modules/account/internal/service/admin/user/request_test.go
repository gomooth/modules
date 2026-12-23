package user

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/gomooth/xerror"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/modules/account/internal/attr"
	moecode "server-api/modules/account/internal/ecode"
)

// TestGenresJSONNumberArray 钉住请求契约的 JSON 形态：genres 必须序列化
// 为 number 数组。角色集必须是 []int8 不能是 []uint8——[]uint8 即 []byte，
// encoding/json 按 base64 字符串序列化成字符串，与响应实体/model.Genres/
// DAO 入参同为 []int8 的 number 数组形状相悖。
func TestGenresJSONNumberArray(t *testing.T) {
	payload, err := json.Marshal(&ModifyRequest{Account: "u", State: 1, Genres: []int8{int8(attr.RoleUser)}})
	require.NoError(t, err)
	assert.Contains(t, string(payload), `"genres":[0]`, "genres 应序列化为 number 数组")
	assert.NotContains(t, string(payload), `"genres":"`, "genres 不得按 base64 字符串序列化（[]uint8 即 []byte 的退化形态）")

	// CreateRequest 双钉：建号请求契约同形态
	createPayload, err := json.Marshal(&CreateRequest{Account: "u", Password: "123456", Genres: []int8{int8(attr.RoleSuper)}})
	require.NoError(t, err)
	assert.Contains(t, string(createPayload), `"genres":[1]`, "CreateRequest genres 应序列化为 number 数组")
	assert.NotContains(t, string(createPayload), `"genres":"`, "CreateRequest genres 不得按 base64 字符串序列化")
}

func TestCreateRequestValidateRejectsUnknownGenre(t *testing.T) {
	in := &CreateRequest{Account: "u1", Password: "123456", Genres: []int8{5}}
	err := in.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "角色")

	// 负值经 validateGenres 的 uint8(genre) 环绕到 128-255 段，同样必须拒绝
	negative := &CreateRequest{Account: "u1", Password: "123456", Genres: []int8{-1}}
	require.Error(t, negative.Validate(), "负 int8 环绕后的未定义角色值应拒绝")
}

func TestModifyRequestValidateRejectsUnknownGenre(t *testing.T) {
	in := &ModifyRequest{Account: "u1", State: 1, Genres: []int8{0, 5}}
	require.Error(t, in.Validate())

	// 负值环绕同理：uint8(-1)=255 是枚举外值，请求层先拒
	negative := &ModifyRequest{Account: "u1", State: 1, Genres: []int8{0, -1}}
	require.Error(t, negative.Validate(), "负 int8 环绕后的未定义角色值应拒绝")
}

func TestCreateRequestValidateAcceptsDuplicateGenres(t *testing.T) {
	in := &CreateRequest{Account: "u1", Password: "123456", Genres: []int8{1, 1}}
	require.NoError(t, in.Validate(), "重复角色值是合法入参（由数据层按集合处理）")
}

func TestModifyRequestValidateRejectsScriptAvatar(t *testing.T) {
	in := &ModifyRequest{Account: "u1", AvatarURL: "javascript:alert(1)", Genres: []int8{0}, State: 1}
	require.Error(t, in.Validate())
}

func TestCreateRequestValidateRejectsScriptAvatar(t *testing.T) {
	in := &CreateRequest{Account: "u1", Password: "123456", AvatarURL: "data:text/html,x", Genres: []int8{0}}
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

func TestValidateEmail(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool // true=应拒绝
	}{
		{"空串放行", "", false},
		{"裸地址", "a@b.com", false},
		{"带显示名拒绝", "Tom <a@b.com>", true},
		{"首尾空白拒绝", " a@b.com", true},
		{"非法", "not-an-email", true},
		{"超长拒绝", strings.Repeat("a", 250) + "@b.com", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := (&CreateRequest{Account: "u", Password: "123456", Genres: []int8{0}, Email: c.in}).Validate()
			if c.want {
				assert.True(t, xerror.IsXCode(err, moecode.UserEmailInvalid), "应返 11015，got %v", err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

// TestModifyRequestOmitsEmptyFields 钉住修改请求契约的可选字段形态：
// 昵称/头像/邮箱/密码「不传=保留原值」语义，零值时不得出现在 JSON 里
// （生成的 TS 类型据此标可选）；必填字段 account/genres/state 任何值都序列化。
func TestModifyRequestOmitsEmptyFields(t *testing.T) {
	payload, err := json.Marshal(&ModifyRequest{})
	require.NoError(t, err)

	var m map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(payload, &m))

	for _, key := range []string{"nickname", "avatarUrl", "email", "password"} {
		assert.NotContains(t, m, key, "可选字段 %s 零值时不应出现在 JSON 里", key)
	}
	for _, key := range []string{"account", "genres", "state"} {
		assert.Contains(t, m, key, "必填字段 %s 应始终序列化", key)
	}
}

// TestCreateRequestOmitsOptionalFields 同款钉创建请求契约：昵称/头像/邮箱
// 可不填，零值省略；必填字段 account/password/genres 始终序列化。
func TestCreateRequestOmitsOptionalFields(t *testing.T) {
	payload, err := json.Marshal(&CreateRequest{})
	require.NoError(t, err)

	var m map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(payload, &m))

	for _, key := range []string{"nickname", "avatarUrl", "email"} {
		assert.NotContains(t, m, key, "可选字段 %s 零值时不应出现在 JSON 里", key)
	}
	for _, key := range []string{"account", "password", "genres"} {
		assert.Contains(t, m, key, "必填字段 %s 应始终序列化", key)
	}
}

func TestModifyEmailTriStateValidation(t *testing.T) {
	in := &ModifyRequest{Account: "u", Genres: []int8{0}, State: 1} // Email nil
	assert.NoError(t, in.Validate())
	empty := ""
	in.Email = &empty
	assert.NoError(t, in.Validate(), "空串=清空语义，放行")
	bad := "x"
	in.Email = &bad
	assert.True(t, xerror.IsXCode(in.Validate(), moecode.UserEmailInvalid))
}
