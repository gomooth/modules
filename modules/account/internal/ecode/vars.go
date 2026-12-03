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
	// NOTE: 11011 会话存储依赖未启用（[account] helper 域 session_store/stateful）
	SessionRedisDisabled = xcode.NewWithMessage(11011, "会话存储需启用 redis（[data.redis] enabled=true 后重启）")
	// NOTE: 11012 开放面签名随机数缺失（[account] openapi 域 auth 全签路径）
	NonceMissing = xcode.NewWithHTTPStatus(11012, http.StatusUnauthorized, "缺少随机数（Nonce 请求头）")
	// NOTE: 11013 开放面请求重放（[account] openapi 域 nonce 查重）
	NonceReused = xcode.NewWithHTTPStatus(11013, http.StatusUnauthorized, "请求重复（nonce 已使用）")
	// NOTE: 11014 修改密码旧密码校验失败（[account] auth 域 passwords）
	OldPasswordMismatch = xcode.NewWithHTTPStatus(11014, http.StatusBadRequest, "原密码错误")
)
