package ecode

import (
	"net/http"
	"testing"

	"github.com/gomooth/xerror/xcode"
	"github.com/stretchr/testify/assert"
)

// TestHTTPStatusMapping 模块错误码 HTTP 出口语义表（11xxx 段）：
// 签名/参数/权限类客户端语义错误按语义出
// 4xx（含 403/405 特例），系统内部错误（11001）维持 500。
func TestHTTPStatusMapping(t *testing.T) {
	cases := []struct {
		name string
		got  xcode.XCode
		want int
		code int
	}{
		{"11001 InternalError", InternalError, http.StatusInternalServerError, 11001},
		{"11002 RequestParamError", RequestParamError, http.StatusBadRequest, 11002},
		{"11003 OpenAPIClosed", OpenAPIClosed, http.StatusForbidden, 11003},
		{"11004 RequestExpired", RequestExpired, http.StatusUnauthorized, 11004},
		{"11005 MethodNotAllow", MethodNotAllow, http.StatusMethodNotAllowed, 11005},
		{"11006 MissRequired", MissRequired, http.StatusBadRequest, 11006},
		{"11007 RequiredParamError", RequiredParamError, http.StatusBadRequest, 11007},
		{"11008 SignError", SignError, http.StatusUnauthorized, 11008},
		{"11009 BusinessError", BusinessError, http.StatusBadRequest, 11009},
		{"11010 RefreshTokenInvalid", RefreshTokenInvalid, http.StatusUnauthorized, 11010},
		{"11015 UserEmailInvalid", UserEmailInvalid, http.StatusBadRequest, 11015},
		{"11016 UserSelfOperationDenied", UserSelfOperationDenied, http.StatusBadRequest, 11016},
		{"11017 UserDeleteSuperDenied", UserDeleteSuperDenied, http.StatusForbidden, 11017},
		{"11018 UserAccountArchived", UserAccountArchived, http.StatusBadRequest, 11018},
		{"11019 UserModifySuperDenied", UserModifySuperDenied, http.StatusForbidden, 11019},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, c.got.HttpStatus(),
				"%s 的 HTTP 出口应为 %d", c.name, c.want)
			assert.Equal(t, c.code, c.got.Code(),
				"%s 的业务码应为 %d", c.name, c.code)
		})
	}
}
