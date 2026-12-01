package ecode

import (
	"net/http"

	"github.com/gomooth/xerror/xcode"
)

var (
	ErrorBadRequest     = xcode.NewWithHTTPStatus(3001, http.StatusBadRequest, "请求数据错误或不存在")
	ErrorVOConverted    = xcode.NewWithHTTPStatus(3002, http.StatusBadRequest, "数据转换失败")
	ErrorRequestData    = xcode.NewWithHTTPStatus(3003, http.StatusBadRequest, "请求数据错误")
	ErrorSavedData      = xcode.NewWithMessage(3004, "数据保存失败")
	ErrorRecordExist    = xcode.NewWithHTTPStatus(3005, http.StatusBadRequest, "数据已存在")
	ErrorHandleFailed   = xcode.NewWithMessage(3006, "操作失败")
	ErrorFileUpload     = xcode.NewWithMessage(3007, "文件上传失败")
	ErrorFileSave       = xcode.NewWithMessage(3008, "文件保存失败")
	ErrorFileInvalid    = xcode.NewWithHTTPStatus(3009, http.StatusBadRequest, "文件格式不合法")
	ErrorPasswordFailed = xcode.NewWithMessage(3010, "密码处理失败")

	ErrorAuthParams      = xcode.NewWithHTTPStatus(4000, http.StatusUnauthorized, "账号或密码错误")
	ErrorAuthFailed      = xcode.NewWithHTTPStatus(4001, http.StatusUnauthorized, "授权登录失败")
	ErrorAuthUse2FA      = xcode.NewWithHTTPStatus(4002, http.StatusUnauthorized, "请输入2FA认证码")
	ErrorAuthCodeInvalid = xcode.NewWithHTTPStatus(4003, http.StatusUnauthorized, "验证码错误")
	ErrorAuthCodeExpired = xcode.NewWithHTTPStatus(4004, http.StatusUnauthorized, "验证码已过期，请刷新验证码")

	// NOTE: 其他业务错误码

)
