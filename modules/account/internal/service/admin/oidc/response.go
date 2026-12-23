package oidc

import (
	authsvc "server-api/modules/account/internal/service/auth"
)

// timeLayout 响应实体时间字段的统一格式（与既有面响应一致）。
const timeLayout = "2006-01-02 15:04:05"

// PublicProviderEntity 登录页公开身份源摘要：永不返回 clientId/clientSecret/
// internalUrl 等配置细节。
type PublicProviderEntity struct {
	ID          uint   `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
}

// ProviderEntity 身份源管理实体（脱敏）：clientSecret 只出 hasClientSecret
// 布尔，密钥明文/密文绝不回显。通用字段平铺（裸嵌 ResponseModel 会被 tygo
// 生成为 any 字段，前端读不到 id/createdTime）。
type ProviderEntity struct {
	ID          uint   `json:"id"`
	CreatedTime string `json:"createdTime"`
	UpdatedTime string `json:"updatedTime"`

	Name string `json:"name"`
	// DisplayName 登录页按钮展示名
	DisplayName string `json:"displayName"`
	// IssuerURL 标准 OIDC Issuer URL（保留原样，含末尾斜杠）
	IssuerURL string `json:"issuerUrl"`
	// InternalURL 可选后端内网访问地址（空=与 IssuerURL 相同）
	InternalURL string `json:"internalUrl,omitempty"`
	// ClientID OAuth2 Client ID
	ClientID string `json:"clientId"`
	// HasClientSecret 是否已配置 Client Secret（密钥本体永不回显）
	HasClientSecret bool `json:"hasClientSecret"`
	// Scopes 空格分隔的请求 scope
	Scopes string `json:"scopes"`
	// RedirectURI 固定回调地址（空=前端按当前 Origin 拼）
	RedirectURI string `json:"redirectUri,omitempty"`
	// Enabled 是否启用
	Enabled bool `json:"enabled"`
	// AutoCreateUser 首次登录未命中绑定时是否自动建号
	AutoCreateUser bool `json:"autoCreateUser"`
	// DefaultRoleID 自动建号授予的默认角色 ID（0=未配置）
	DefaultRoleID uint `json:"defaultRoleId"`
	// AutoBindByAccount 是否允许按账号名自动关联
	AutoBindByAccount bool `json:"autoBindByAccount"`
	// AccountClaim 账号名映射 claim
	AccountClaim string `json:"accountClaim"`
	// InsecureSkipVerify 后端访问自签证书 IdP 时跳过 TLS 校验
	InsecureSkipVerify bool `json:"insecureSkipVerify"`
	// SortOrder 登录页展示顺序
	SortOrder int `json:"sortOrder"`
	// Status 最近一次测试连接结果（""=未测试 / ok / error）
	Status string `json:"status"`
	// Message 最近一次测试连接结果说明（失败原因，供列表页直接展示）
	Message string `json:"message,omitempty"`
	// CheckedTime 最近一次测试连接时间（未测试为空）
	CheckedTime string `json:"checkedTime,omitempty"`
	// BindCount 未解绑绑定数（列表页「已绑定人数」列）
	BindCount int64 `json:"bindCount"`
}

// TestProviderResult 测试连接结果：除状态外附探测到的端点摘要，前端可直接
// 展示「连上了什么」。
type TestProviderResult struct {
	// ProviderID 被测试的身份源
	ProviderID uint `json:"providerId"`
	// Status 测试结果：ok / error
	Status string `json:"status"`
	// Message 失败原因（成功为空）
	Message string `json:"message,omitempty"`
	// CheckedTime 测试时间
	CheckedTime string `json:"checkedTime"`
	// Issuer IdP 宣称的 issuer（与配置逐字符一致才算成功）
	Issuer string `json:"issuer,omitempty"`
	// AuthorizationEndpoint 授权端点
	AuthorizationEndpoint string `json:"authorizationEndpoint,omitempty"`
	// TokenEndpoint 令牌端点
	TokenEndpoint string `json:"tokenEndpoint,omitempty"`
	// JwksURI JWKS 端点
	JwksURI string `json:"jwksUri,omitempty"`
	// UserInfoEndpoint 用户信息端点（IdP 未提供时为空）
	UserInfoEndpoint string `json:"userInfoEndpoint,omitempty"`
	// Algorithms 支持的 id_token 签名算法
	Algorithms []string `json:"algorithms,omitempty"`
}

// BindingEntity OIDC 绑定实体（外部身份快照）：登录回调绑定模式的返回体，
// 也是管理侧绑定实体的基础字段。
type BindingEntity struct {
	ID uint `json:"id"`
	// ProviderID 身份源 ID
	ProviderID uint `json:"providerId"`
	// UserID 本地用户 ID
	UserID uint `json:"userId"`
	// Subject OIDC sub
	Subject string `json:"subject"`
	// Username IdP 返回的 preferred_username 快照
	Username string `json:"username,omitempty"`
	// Email IdP 返回的 email 快照
	Email string `json:"email,omitempty"`
	// Nickname IdP 返回的 name 快照
	Nickname string `json:"nickname,omitempty"`
	// BindTime 绑定建立时间
	BindTime string `json:"bindTime"`
	// LastLoginTime 最近一次经该绑定登录的时间（从未登录为空）
	LastLoginTime string `json:"lastLoginTime,omitempty"`
}

// ProviderBindingEntity 管理侧绑定实体：绑定快照 + 本地用户与身份源展示字段
// （绑定管理抽屉/按用户查绑定共用）。
type ProviderBindingEntity struct {
	BindingEntity `tstype:"-,extends"`

	// ProviderName 身份源标识名（按用户查绑定时区分来源）
	ProviderName string `json:"providerName"`
	// ProviderDisplayName 身份源展示名
	ProviderDisplayName string `json:"providerDisplayName"`
	// UserAccount 本地用户账号
	UserAccount string `json:"userAccount"`
	// UserNickname 本地用户昵称
	UserNickname string `json:"userNickname"`
	// UserState 本地用户状态（1 有效 / -1 禁用）
	UserState int8 `json:"userState"`
	// UserStateText 本地用户状态文案
	UserStateText string `json:"userStateText"`
}

// MyProviderBindingEntity 个人绑定页条目：启用身份源 × 当前用户绑定状态。
type MyProviderBindingEntity struct {
	// ProviderID 身份源 ID
	ProviderID uint `json:"providerId"`
	// Name 身份源标识名
	Name string `json:"name"`
	// DisplayName 登录页按钮展示名
	DisplayName string `json:"displayName"`
	// Bound 当前用户是否已绑定该身份源
	Bound bool `json:"bound"`
	// HasPassword 当前用户是否已设置本地密码
	HasPassword bool `json:"hasPassword"`
	// CanUnbind 可否自助解绑（有本地密码，或名下绑定数 ≥2——防锁死保护）
	CanUnbind bool `json:"canUnbind"`
	// Binding 绑定记录（未绑定为空）
	Binding *BindingEntity `json:"binding,omitempty"`
}

// MyBindingsResponse 个人绑定页响应：启用身份源全集 + 本地密码标记。
type MyBindingsResponse struct {
	// HasPassword 当前用户是否已设置本地密码
	HasPassword bool `json:"hasPassword"`
	// Items 全部启用身份源的绑定状态条目
	Items []*MyProviderBindingEntity `json:"items"`
}

// 授权回调的返回形态（登录与绑定共用一条回调接口）。
const (
	// ModeLogin 登录模式：返回 token
	ModeLogin = "login"
	// ModeBind 绑定模式：返回 binding
	ModeBind = "bind"
)

// AuthorizeResponse 发起授权返回：浏览器跳转地址（含 PKCE/state/nonce）。
type AuthorizeResponse struct {
	AuthorizeURL string `json:"authorizeUrl"`
}

// CallbackResponse 回调换票返回：mode 区分登录（token）与绑定（binding）。
type CallbackResponse struct {
	// Mode login=登录签发会话 / bind=完成账号绑定
	Mode string `json:"mode"`
	// Token 管理端会话（mode=login 时返回，复用密码登录同款结构）
	Token *authsvc.TokenEntity `json:"token,omitempty"`
	// Binding 绑定记录（mode=bind 时返回）
	Binding *BindingEntity `json:"binding,omitempty"`
}
