package ecode

import (
	"net/http"

	"github.com/gomooth/xerror/xcode"
)

// 通用语义码，号段 100xx/101xx（族平台 10 段内：原 3xxx → 100xx、
// 原 4xxx → 101xx）。<10000 段归还中立库（仅上游保留码）。
var (
	ErrorBadRequest     = xcode.NewWithHTTPStatus(10001, http.StatusBadRequest, "请求数据错误或不存在")
	ErrorRequestData    = xcode.NewWithHTTPStatus(10003, http.StatusBadRequest, "请求数据错误")
	ErrorSavedData      = xcode.NewWithMessage(10004, "数据保存失败")
	ErrorRecordExist    = xcode.NewWithHTTPStatus(10005, http.StatusBadRequest, "数据已存在")
	ErrorHandleFailed   = xcode.NewWithMessage(10006, "操作失败")
	ErrorFileUpload     = xcode.NewWithMessage(10007, "文件上传失败")
	ErrorFileSave       = xcode.NewWithMessage(10008, "文件保存失败")
	ErrorFileInvalid    = xcode.NewWithHTTPStatus(10009, http.StatusBadRequest, "文件格式不合法")
	ErrorPasswordFailed = xcode.NewWithMessage(10010, "密码处理失败")

	ErrorAuthParams      = xcode.NewWithHTTPStatus(10100, http.StatusUnauthorized, "账号或密码错误")
	ErrorAuthFailed      = xcode.NewWithHTTPStatus(10101, http.StatusUnauthorized, "授权登录失败")
	ErrorAuthUse2FA      = xcode.NewWithHTTPStatus(10102, http.StatusUnauthorized, "请输入2FA认证码")
	ErrorAuthCodeInvalid = xcode.NewWithHTTPStatus(10103, http.StatusUnauthorized, "验证码错误")
	ErrorAuthCodeExpired = xcode.NewWithHTTPStatus(10104, http.StatusUnauthorized, "验证码已过期，请刷新验证码")

	// NOTE: 新错误码加在此处之前

)

func init() {
	xcode.Register(
		ErrorBadRequest, ErrorRequestData, ErrorSavedData, ErrorRecordExist,
		ErrorHandleFailed, ErrorFileUpload, ErrorFileSave, ErrorFileInvalid, ErrorPasswordFailed,
		ErrorAuthParams, ErrorAuthFailed, ErrorAuthUse2FA, ErrorAuthCodeInvalid, ErrorAuthCodeExpired,
	)
}
