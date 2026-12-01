package ecode

import (
	"net/http"

	"github.com/gomooth/xerror/xcode"
)

var (
	InternalError      = xcode.NewWithMessage(11001, "系统内部错误")
	RequestParamError  = xcode.NewWithHTTPStatus(11002, http.StatusBadRequest, "请求参数错误")
	OpenAPIClosed      = xcode.NewWithHTTPStatus(11003, http.StatusForbidden, "未被授权访问")
	RequestExpired     = xcode.NewWithHTTPStatus(11004, http.StatusUnauthorized, "请求已过期")
	MethodNotAllow     = xcode.NewWithHTTPStatus(11005, http.StatusMethodNotAllowed, "请求方式不支持")
	MissRequired       = xcode.NewWithHTTPStatus(11006, http.StatusBadRequest, "必填参数未设置")
	RequiredParamError = xcode.NewWithHTTPStatus(11007, http.StatusBadRequest, "必填参数错误")
	SignError          = xcode.NewWithHTTPStatus(11008, http.StatusUnauthorized, "签名错误")
	BusinessError      = xcode.NewWithHTTPStatus(11009, http.StatusBadRequest, "业务系统错误")
	// NOTE: 11010 刷新凭证（[account] auth 域 tokens/refresh）
	RefreshTokenInvalid = xcode.NewWithHTTPStatus(11010, http.StatusUnauthorized, "刷新凭证无效或已失效")
)
