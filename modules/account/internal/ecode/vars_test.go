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
	}{
		{"11001 InternalError", InternalError, http.StatusInternalServerError},
		{"11002 RequestParamError", RequestParamError, http.StatusBadRequest},
		{"11003 OpenAPIClosed", OpenAPIClosed, http.StatusForbidden},
		{"11004 RequestExpired", RequestExpired, http.StatusUnauthorized},
		{"11005 MethodNotAllow", MethodNotAllow, http.StatusMethodNotAllowed},
		{"11006 MissRequired", MissRequired, http.StatusBadRequest},
		{"11007 RequiredParamError", RequiredParamError, http.StatusBadRequest},
		{"11008 SignError", SignError, http.StatusUnauthorized},
		{"11009 BusinessError", BusinessError, http.StatusBadRequest},
		{"11010 RefreshTokenInvalid", RefreshTokenInvalid, http.StatusUnauthorized},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, c.got.HttpStatus(),
				"%s 的 HTTP 出口应为 %d", c.name, c.want)
		})
	}
}
