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
		{"11020 OIDCProviderNameExists", OIDCProviderNameExists, http.StatusBadRequest, 11020},
		{"11021 OIDCProviderNotFound", OIDCProviderNotFound, http.StatusNotFound, 11021},
		{"11022 OIDCProviderDisabled", OIDCProviderDisabled, http.StatusBadRequest, 11022},
		{"11023 OIDCSecretKeyNotConfigured", OIDCSecretKeyNotConfigured, http.StatusInternalServerError, 11023},
		{"11024 OIDCProviderHasBindings", OIDCProviderHasBindings, http.StatusBadRequest, 11024},
		{"11025 OIDCAlreadyBound", OIDCAlreadyBound, http.StatusConflict, 11025},
		{"11026 OIDCUserNotBound", OIDCUserNotBound, http.StatusForbidden, 11026},
		{"11027 OIDCUserDisabled", OIDCUserDisabled, http.StatusForbidden, 11027},
		{"11028 OIDCNoLoginRole", OIDCNoLoginRole, http.StatusForbidden, 11028},
		{"11029 OIDCUnbindLastAuth", OIDCUnbindLastAuth, http.StatusBadRequest, 11029},
		{"11030 OIDCAutoBindSuperDenied", OIDCAutoBindSuperDenied, http.StatusForbidden, 11030},
		{"11031 OIDCNoLocalPassword", OIDCNoLocalPassword, http.StatusBadRequest, 11031},
		{"11032 OIDCStateInvalid", OIDCStateInvalid, http.StatusBadRequest, 11032},
		{"11033 OIDCExchangeFailed", OIDCExchangeFailed, http.StatusBadGateway, 11033},
		{"11034 OIDCDefaultRoleInvalid", OIDCDefaultRoleInvalid, http.StatusBadRequest, 11034},
		{"11035 OIDCStateUserMismatch", OIDCStateUserMismatch, http.StatusForbidden, 11035},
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
