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
	// NOTE: 11015 可选邮箱格式/长度校验（[account] admin user 域 create/modify request.go）
	UserEmailInvalid = xcode.NewWithHTTPStatus(11015, http.StatusBadRequest, "邮箱格式不正确")
	// NOTE: 11016 管理端账号自操作拦截（[account] admin user 域 modify/delete）
	UserSelfOperationDenied = xcode.NewWithHTTPStatus(11016, http.StatusBadRequest, "不能禁用或删除当前登录账号")
	// NOTE: 11017 超管账号删除保护（[account] admin user 域 modify/delete）
	UserDeleteSuperDenied = xcode.NewWithHTTPStatus(11017, http.StatusForbidden, "不能删除或禁用超级管理员账号")
	// NOTE: 11018 账号名撞历史软删行（[account] admin user 域 create/modify）
	UserAccountArchived = xcode.NewWithHTTPStatus(11018, http.StatusBadRequest, "账号名已被使用（含已删除账号），请更换账号名")
	// NOTE: 11019 非超管修改/禁用超管账号拦截（[account] admin user 域 modify/create）
	UserModifySuperDenied = xcode.NewWithHTTPStatus(11019, http.StatusForbidden, "无权修改或禁用超级管理员账号")
	// NOTE: 11020 身份源标识名查重（[account] oidc 域 providers）
	OIDCProviderNameExists = xcode.NewWithHTTPStatus(11020, http.StatusBadRequest, "身份源标识名已存在")
	// NOTE: 11021 身份源详情未命中（[account] oidc 域 providers）
	OIDCProviderNotFound = xcode.NewWithHTTPStatus(11021, http.StatusNotFound, "身份源不存在")
	// NOTE: 11022 登录/绑定仅限启用身份源（[account] oidc 域 providers）
	OIDCProviderDisabled = xcode.NewWithHTTPStatus(11022, http.StatusBadRequest, "身份源未启用")
	// NOTE: 11023 凭证加密密钥未配置（[account] oidc 域 providers secrets）
	OIDCSecretKeyNotConfigured = xcode.NewWithHTTPStatus(11023, http.StatusInternalServerError, "凭证加密密钥未配置，无法保存或读取身份源密钥")
	// NOTE: 11024 身份源删除前绑定清空校验（[account] oidc 域 providers）
	OIDCProviderHasBindings = xcode.NewWithHTTPStatus(11024, http.StatusBadRequest, "该身份源仍存在已绑定账号，请先解除绑定后再删除")
	// NOTE: 11025 外部账号/本地用户绑定唯一性（[account] oidc 域 binds）
	OIDCAlreadyBound = xcode.NewWithHTTPStatus(11025, http.StatusConflict, "该外部账号或当前用户已存在绑定关系")
	// NOTE: 11026 未绑定且未开启自动建号（[account] oidc 域 flow 登录）
	OIDCUserNotBound = xcode.NewWithHTTPStatus(11026, http.StatusForbidden, "该外部账号未绑定平台账号，请联系管理员或登录后手动绑定")
	// NOTE: 11027 OIDC 登录用户禁用拦截（[account] oidc 域 flow 登录）
	OIDCUserDisabled = xcode.NewWithHTTPStatus(11027, http.StatusForbidden, "账号已被禁用，请联系管理员")
	// NOTE: 11028 OIDC 登录管理端角色门（[account] oidc 域 flow 登录）
	OIDCNoLoginRole = xcode.NewWithHTTPStatus(11028, http.StatusForbidden, "账号暂无管理端登录权限，请联系管理员分配角色")
	// NOTE: 11029 解绑最后一个外部登录方式校验（[account] oidc 域 binds 解绑）
	OIDCUnbindLastAuth = xcode.NewWithHTTPStatus(11029, http.StatusBadRequest, "未设置本地密码时不能解绑最后一个外部登录方式")
	// NOTE: 11030 按账号自动匹配超管防接管（[account] oidc 域 flow 自动绑定）
	OIDCAutoBindSuperDenied = xcode.NewWithHTTPStatus(11030, http.StatusForbidden, "超级管理员账号不支持自动关联，请使用本地密码登录后手动绑定")
	// NOTE: 11031 无本地密码改密拦截（[account] auth 域 passwords）
	OIDCNoLocalPassword = xcode.NewWithHTTPStatus(11031, http.StatusBadRequest, "当前账号未设置本地密码，不支持修改密码")
	// NOTE: 11032 授权状态一次性消费/有效期（[account] oidc 域 state）
	OIDCStateInvalid = xcode.NewWithHTTPStatus(11032, http.StatusBadRequest, "登录授权状态无效或已过期，请重新发起")
	// NOTE: 11033 身份源令牌交换/验签失败（[account] oidc 域 flow 回调）
	OIDCExchangeFailed = xcode.NewWithHTTPStatus(11033, http.StatusBadGateway, "身份源认证交换失败，请稍后重试或改用本地账号登录")
	// NOTE: 11034 自动建号默认角色有效性校验（[account] oidc 域 providers）
	OIDCDefaultRoleInvalid = xcode.NewWithHTTPStatus(11034, http.StatusBadRequest, "默认角色不存在、未启用或不可设为超级管理员")
	// NOTE: 11035 绑定用途 state 归属校验（[account] oidc 域 state 绑定）
	OIDCStateUserMismatch = xcode.NewWithHTTPStatus(11035, http.StatusForbidden, "授权状态与当前登录账号不一致，请重新发起绑定")
)
