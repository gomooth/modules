package ecode

import (
	"net/http"
	"testing"

	"github.com/gomooth/xerror/xcode"
	"github.com/stretchr/testify/assert"
)

// TestHTTPStatusMapping 通用错误码 HTTP 出口语义表（mq-metrics 收敛线
// Task 11）：客户端语义错误（3xxx 请求/数据、4xxx 认证）按语义出 4xx，
// 服务端故障（保存/上传/处理失败族）维持 500——restful 出口渲染
// e.HttpStatus()（pkg/http/restful），本表锚定两族口径不回退。
func TestHTTPStatusMapping(t *testing.T) {
	cases := []struct {
		name string
		got  xcode.XCode
		want int
	}{
		// 3xxx 请求/数据错误 → 400（客户端语义）
		{"3001 ErrorBadRequest", ErrorBadRequest, http.StatusBadRequest},
		{"3002 ErrorVOConverted", ErrorVOConverted, http.StatusBadRequest},
		{"3003 ErrorRequestData", ErrorRequestData, http.StatusBadRequest},
		{"3005 ErrorRecordExist", ErrorRecordExist, http.StatusBadRequest},
		{"3009 ErrorFileInvalid", ErrorFileInvalid, http.StatusBadRequest},
		// 3xxx 服务端故障 → 500（维持）
		{"3004 ErrorSavedData", ErrorSavedData, http.StatusInternalServerError},
		{"3006 ErrorHandleFailed", ErrorHandleFailed, http.StatusInternalServerError},
		{"3007 ErrorFileUpload", ErrorFileUpload, http.StatusInternalServerError},
		{"3008 ErrorFileSave", ErrorFileSave, http.StatusInternalServerError},
		{"3010 ErrorPasswordFailed", ErrorPasswordFailed, http.StatusInternalServerError},
		// 4xxx 认证/授权错误 → 401
		{"4000 ErrorAuthParams", ErrorAuthParams, http.StatusUnauthorized},
		{"4001 ErrorAuthFailed", ErrorAuthFailed, http.StatusUnauthorized},
		{"4002 ErrorAuthUse2FA", ErrorAuthUse2FA, http.StatusUnauthorized},
		{"4003 ErrorAuthCodeInvalid", ErrorAuthCodeInvalid, http.StatusUnauthorized},
		{"4004 ErrorAuthCodeExpired", ErrorAuthCodeExpired, http.StatusUnauthorized},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, c.got.HttpStatus(),
				"%s 的 HTTP 出口应为 %d", c.name, c.want)
		})
	}
}
