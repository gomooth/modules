// Package oidc OIDC 身份源管理与绑定管理服务（管理面）。
package oidc

import (
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	httmodel "github.com/gomooth/pkg/http/httpmodel"
	"github.com/gomooth/xerror"

	oidc "server-api/modules/account/internal/oidc"
)

// 字段长度上限（对应 oidc_providers 表各列长度）。
const (
	providerNameMaxLen   = 63
	providerDispNameMax  = 64
	providerURLMaxLen    = 255
	providerClientIDMax  = 128
	providerScopesMaxLen = 255
)

// providerNamePattern 标识名字符集：字母/数字/-/_（表列唯一索引全量唯一、
// 不豁免软删行——同名重建由 DAO 建入前先清软删撞键行保证）。
var providerNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// accountClaims account_claim 的取值白名单（用于生成新账号名与可选匹配本地账号）。
var accountClaims = map[string]bool{
	"preferred_username": true,
	"email":              true,
	"sub":                true,
}

// CreateProviderRequest 创建身份源。clientSecret 传明文（后端加密落库）；
// Public Client 不带密钥可留空。
type CreateProviderRequest struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	// IssuerURL 标准 OIDC Issuer URL（保留用户输入原样：仅去首尾空白，不剥离末尾斜杠——
	// iss 校验逐字符比对）
	IssuerURL string `json:"issuerUrl"`
	// InternalURL 可选的后端内网访问地址（仅 scheme://host[:port]，空=与 IssuerURL 相同）
	InternalURL string `json:"internalUrl,omitempty"`
	// ClientID OAuth2 Client ID
	ClientID string `json:"clientId"`
	// ClientSecret OAuth2 Client Secret 明文（服务端加密落库；响应永不回显）
	ClientSecret string `json:"clientSecret,omitempty"`
	// Scopes 空格分隔的请求 scope（空=默认 openid profile email，后端强制确保含 openid）
	Scopes string `json:"scopes,omitempty"`
	// RedirectURI 可选的固定回调地址（空=前端按当前 Origin 拼 /auth/oidc/callback）
	RedirectURI string `json:"redirectUri,omitempty"`
	// Enabled 是否启用（创建默认关闭，测试连接通过后再启用）
	Enabled bool `json:"enabled,omitempty"`
	// AutoCreateUser 首次登录未命中绑定时是否自动创建本地用户
	AutoCreateUser bool `json:"autoCreateUser,omitempty"`
	// DefaultRoleID 自动建号授予的默认 RBAC 角色 ID（autoCreateUser=true 时必经角色钩子校验）
	DefaultRoleID uint `json:"defaultRoleId,omitempty"`
	// AutoBindByAccount 未命中绑定时是否允许按 accountClaim 匹配本地账号自动绑定
	AutoBindByAccount bool `json:"autoBindByAccount,omitempty"`
	// AccountClaim 账号名映射 claim（空=默认 preferred_username）
	AccountClaim string `json:"accountClaim,omitempty"`
	// InsecureSkipVerify 后端访问自签证书 IdP 时跳过 TLS 校验
	InsecureSkipVerify bool `json:"insecureSkipVerify,omitempty"`
	// SortOrder 登录页展示顺序（升序）
	SortOrder int `json:"sortOrder,omitempty"`
}

// Validate 请求校验：纯语法/类型检查在此层完成；重名、默认角色有效性等
// 数据依赖校验在 service 中完成。
func (in *CreateProviderRequest) Validate() error {
	if err := validateProviderName(in.Name); err != nil {
		return err
	}
	if err := validateDisplayName(in.DisplayName); err != nil {
		return err
	}
	if err := validateIssuerURL(in.IssuerURL); err != nil {
		return err
	}
	// internal_url 仅 scheme://host[:port]：形态规则在协议层有一份权威实现，
	// 这里复用同一条（双处校验同源，规则漂移即协议层用例红）
	if err := oidc.ValidateInternalURL(strings.TrimSpace(in.InternalURL)); err != nil {
		return err
	}
	if len(in.ClientID) == 0 {
		return xerror.New("Client ID 不能为空")
	}
	if utf8.RuneCountInString(in.ClientID) > providerClientIDMax {
		return xerror.New("Client ID 不能超过 128 个字符")
	}
	if utf8.RuneCountInString(in.Scopes) > providerScopesMaxLen {
		return xerror.New("Scopes 不能超过 255 个字符")
	}
	if err := validateRedirectURI(in.RedirectURI); err != nil {
		return err
	}
	if len(in.AccountClaim) > 0 && !accountClaims[in.AccountClaim] {
		return xerror.New("账号名映射 Claim 须为 preferred_username / email / sub")
	}
	return nil
}

// ModifyProviderRequest 修改身份源：除 clientSecret 外整体替换（省略的字段被
// 重置，调用方须发送完整对象——故字段平铺、不嵌入创建请求，避免 tygo 把可
// 不传字段生成为修改类型的可选字段）。
type ModifyProviderRequest struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	// IssuerURL 保留用户输入原样（不剥离末尾斜杠）
	IssuerURL string `json:"issuerUrl"`
	// InternalURL 仅 scheme://host[:port]（空=与 IssuerURL 相同）
	InternalURL string `json:"internalUrl"`
	// ClientID OAuth2 Client ID
	ClientID string `json:"clientId"`
	// ClientSecret 留空=保留原密文不变（唯一合并语义字段，故可省略）；传非空值才覆盖
	ClientSecret string `json:"clientSecret,omitempty"`
	// Scopes 空格分隔（空=默认 openid profile email）
	Scopes string `json:"scopes"`
	// RedirectURI 固定回调地址（空=前端按当前 Origin 拼）
	RedirectURI string `json:"redirectUri"`
	// Enabled 是否启用
	Enabled bool `json:"enabled"`
	// AutoCreateUser 首次登录未命中绑定时是否自动创建本地用户
	AutoCreateUser bool `json:"autoCreateUser"`
	// DefaultRoleID 默认角色 ID（AutoCreateUser=true 时必经角色钩子校验）
	DefaultRoleID uint `json:"defaultRoleId"`
	// AutoBindByAccount 是否允许按账号名自动关联
	AutoBindByAccount bool `json:"autoBindByAccount"`
	// AccountClaim 账号名映射 claim（空=默认 preferred_username）
	AccountClaim string `json:"accountClaim"`
	// InsecureSkipVerify 后端访问自签证书 IdP 时跳过 TLS 校验
	InsecureSkipVerify bool `json:"insecureSkipVerify"`
	// SortOrder 登录页展示顺序（升序）
	SortOrder int `json:"sortOrder"`
}

// Validate 修改请求校验：字段集与创建一致（clientSecret 无格式约束）。
func (in *ModifyProviderRequest) Validate() error {
	if err := validateProviderName(in.Name); err != nil {
		return err
	}
	if err := validateDisplayName(in.DisplayName); err != nil {
		return err
	}
	if err := validateIssuerURL(in.IssuerURL); err != nil {
		return err
	}
	if err := oidc.ValidateInternalURL(strings.TrimSpace(in.InternalURL)); err != nil {
		return err
	}
	if len(in.ClientID) == 0 {
		return xerror.New("Client ID 不能为空")
	}
	if utf8.RuneCountInString(in.ClientID) > providerClientIDMax {
		return xerror.New("Client ID 不能超过 128 个字符")
	}
	if utf8.RuneCountInString(in.Scopes) > providerScopesMaxLen {
		return xerror.New("Scopes 不能超过 255 个字符")
	}
	if err := validateRedirectURI(in.RedirectURI); err != nil {
		return err
	}
	if len(in.AccountClaim) > 0 && !accountClaims[in.AccountClaim] {
		return xerror.New("账号名映射 Claim 须为 preferred_username / email / sub")
	}
	return nil
}

// validateProviderName 标识名：必填、字符集字母/数字/-/_、长度 ≤63。
func validateProviderName(name string) error {
	if len(name) == 0 {
		return xerror.New("身份源标识名不能为空")
	}
	if len(name) > providerNameMaxLen {
		return xerror.New("身份源标识名不能超过 63 个字符")
	}
	if !providerNamePattern.MatchString(name) {
		return xerror.New("身份源标识名仅支持字母、数字、连字符与下划线")
	}
	return nil
}

// validateDisplayName 展示名：必填、按 rune ≤64（登录页按钮文案，中文计 1）。
func validateDisplayName(name string) error {
	if len(name) == 0 {
		return xerror.New("身份源展示名不能为空")
	}
	if utf8.RuneCountInString(name) > providerDispNameMax {
		return xerror.New("身份源展示名不能超过 64 个字符")
	}
	return nil
}

// validateIssuerURL Issuer URL：必填、http/https 绝对地址（末尾斜杠不剥离，
// 仅要求形态合法——iss 与 IdP 宣称逐字符比对是协议层职责）。
func validateIssuerURL(raw string) error {
	issuer := strings.TrimSpace(raw)
	if len(issuer) == 0 {
		return xerror.New("Issuer URL 不能为空")
	}
	if utf8.RuneCountInString(issuer) > providerURLMaxLen {
		return xerror.New("Issuer URL 不能超过 255 个字符")
	}
	u, err := url.Parse(issuer)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
		return xerror.New("Issuer URL 须为 http/https 绝对地址")
	}
	return nil
}

// validateRedirectURI 固定回调地址：可空；非空须为 http/https 绝对地址。
func validateRedirectURI(raw string) error {
	if len(raw) == 0 {
		return nil
	}
	if utf8.RuneCountInString(raw) > providerURLMaxLen {
		return xerror.New("回调地址不能超过 255 个字符")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
		return xerror.New("回调地址须为 http/https 绝对地址")
	}
	return nil
}

// PaginateBindingsRequest 身份源绑定分页入参（GET query 绑定）。
type PaginateBindingsRequest struct {
	// 嵌入的通用搜索参数与下面的查询字段在 JSON 里平铺；tstype 标签只供 tygo
	// 生成前端类型（生成为 extends）。
	httmodel.SearchRequest `tstype:"-,extends"`

	// ProviderID 身份源 ID（必填：绑定管理抽屉按身份源展示）
	ProviderID uint `json:"providerId" form:"providerId"`
	// Keyword 关键词：匹配本地用户 account / nickname 的包含（空=不过滤）
	Keyword string `json:"keyword,omitempty" form:"keyword"`
}

// Validate 绑定分页必须锚定身份源。
func (in *PaginateBindingsRequest) Validate() error {
	if in.ProviderID == 0 {
		return xerror.New("身份源 ID 不能为空")
	}
	return nil
}

// AuthorizeLoginRequest 发起 OIDC 登录授权入参（公开接口）。
type AuthorizeLoginRequest struct {
	// RedirectURI 前端回调页地址（window.location.origin + /auth/oidc/callback；
	// 服务端做白名单校验，见 flow 层）
	RedirectURI string `json:"redirectUri"`
}

// Validate 回调地址可空：身份源配置了固定 redirect_uri 时不传即用配置值；
// 动态模式下空值由 flow 层 resolveRedirectURI 白名单校验拒 400（白名单需要
// 请求头 Origin/Host，归 flow 层）。
func (in *AuthorizeLoginRequest) Validate() error {
	return nil
}

// AuthorizeBindRequest 发起当前用户 OIDC 绑定授权入参（自助接口）。
type AuthorizeBindRequest struct {
	// ProviderID 要绑定的身份源 ID
	ProviderID uint `json:"providerId"`
	// RedirectURI 前端回调页地址
	RedirectURI string `json:"redirectUri"`
}

// Validate 身份源必填；回调地址可空（同 AuthorizeLoginRequest——固定
// redirect_uri 的身份源允许不传，动态模式空值由 flow 层拒 400）。
func (in *AuthorizeBindRequest) Validate() error {
	if in.ProviderID == 0 {
		return xerror.New("身份源 ID 不能为空")
	}
	return nil
}

// CallbackRequest OIDC 回调换票入参（登录与绑定共用）。
type CallbackRequest struct {
	// Code IdP 回调携带的授权码
	Code string `json:"code"`
	// State 发起授权时返回的状态码（Redis 一次性）
	State string `json:"state"`
}

// Validate 授权码与状态码必填。
func (in *CallbackRequest) Validate() error {
	if len(in.Code) == 0 {
		return xerror.New("授权码不能为空")
	}
	if len(in.State) == 0 {
		return xerror.New("授权状态不能为空")
	}
	return nil
}
