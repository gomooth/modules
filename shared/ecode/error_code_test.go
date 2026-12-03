package ecode

import (
	"net/http"
	"testing"

	"github.com/gomooth/xerror/xcode"
	"github.com/stretchr/testify/assert"
)

// TestHTTPStatusMapping 通用错误码 HTTP 出口语义表：客户端语义错误（100xx 请求/数据、101xx 认证）按语义出 4xx，
// 服务端故障（保存/上传/处理失败族）维持 500——restful 出口渲染
// e.HttpStatus()（pkg/http/restful），本表锚定两族口径不回退。
func TestHTTPStatusMapping(t *testing.T) {
	cases := []struct {
		name string
		got  xcode.XCode
		want int
	}{
		// 100xx 请求/数据错误 → 400（客户端语义）
		{"10001 ErrorBadRequest", ErrorBadRequest, http.StatusBadRequest},
		{"10003 ErrorRequestData", ErrorRequestData, http.StatusBadRequest},
		{"10005 ErrorRecordExist", ErrorRecordExist, http.StatusBadRequest},
		{"10009 ErrorFileInvalid", ErrorFileInvalid, http.StatusBadRequest},
		// 100xx 服务端故障 → 500（维持）
		{"10004 ErrorSavedData", ErrorSavedData, http.StatusInternalServerError},
		{"10006 ErrorHandleFailed", ErrorHandleFailed, http.StatusInternalServerError},
		{"10007 ErrorFileUpload", ErrorFileUpload, http.StatusInternalServerError},
		{"10008 ErrorFileSave", ErrorFileSave, http.StatusInternalServerError},
		{"10010 ErrorPasswordFailed", ErrorPasswordFailed, http.StatusInternalServerError},
		// 101xx 认证/授权错误 → 401
		{"10100 ErrorAuthParams", ErrorAuthParams, http.StatusUnauthorized},
		{"10101 ErrorAuthFailed", ErrorAuthFailed, http.StatusUnauthorized},
		{"10102 ErrorAuthUse2FA", ErrorAuthUse2FA, http.StatusUnauthorized},
		{"10103 ErrorAuthCodeInvalid", ErrorAuthCodeInvalid, http.StatusUnauthorized},
		{"10104 ErrorAuthCodeExpired", ErrorAuthCodeExpired, http.StatusUnauthorized},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, c.got.HttpStatus(),
				"%s 的 HTTP 出口应为 %d", c.name, c.want)
		})
	}
}

// TestEcodeValues 锁定通用语义码的新码值（5 位 10 段族平台码）：
// 原 3xxx → 100xx、原 4xxx → 101xx，<10000 段归还中立库。
func TestEcodeValues(t *testing.T) {
	cases := []struct {
		name string
		got  xcode.XCode
		want int
	}{
		{"ErrorBadRequest", ErrorBadRequest, 10001},
		{"ErrorRequestData", ErrorRequestData, 10003},
		{"ErrorSavedData", ErrorSavedData, 10004},
		{"ErrorRecordExist", ErrorRecordExist, 10005},
		{"ErrorHandleFailed", ErrorHandleFailed, 10006},
		{"ErrorFileUpload", ErrorFileUpload, 10007},
		{"ErrorFileSave", ErrorFileSave, 10008},
		{"ErrorFileInvalid", ErrorFileInvalid, 10009},
		{"ErrorPasswordFailed", ErrorPasswordFailed, 10010},
		{"ErrorAuthParams", ErrorAuthParams, 10100},
		{"ErrorAuthFailed", ErrorAuthFailed, 10101},
		{"ErrorAuthUse2FA", ErrorAuthUse2FA, 10102},
		{"ErrorAuthCodeInvalid", ErrorAuthCodeInvalid, 10103},
		{"ErrorAuthCodeExpired", ErrorAuthCodeExpired, 10104},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, c.got.Code(),
				"%s 应为 %d", c.name, c.want)
		})
	}
}

// TestEcodeRegistered 断言 15 码已登记全局注册表（对已注册码再 Register 应 panic）——
// 登记后跨仓撞号由注册表机器闸兜底。
func TestEcodeRegistered(t *testing.T) {
	codes := []xcode.XCode{
		ErrorBadRequest, ErrorRequestData, ErrorSavedData, ErrorRecordExist,
		ErrorHandleFailed, ErrorFileUpload, ErrorFileSave, ErrorFileInvalid, ErrorPasswordFailed,
		ErrorAuthParams, ErrorAuthFailed, ErrorAuthUse2FA, ErrorAuthCodeInvalid, ErrorAuthCodeExpired,
	}
	for _, c := range codes {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("code %d not registered: Register did not panic on duplicate", c.Code())
				}
			}()
			xcode.Register(c)
		}()
	}
}
