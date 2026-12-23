// Package oidc OIDC 协议客户端（纯协议库包，无 HTTP 路由、不连 DB/Redis）：
// 身份源发现（Discovery）、授权 URL 构造（PKCE S256 + nonce）、授权码交换与
// id_token 验签（issuer/audience/exp 逐项校验，nonce 由本层比对）；id_token 缺
// profile claims 时经 /userinfo 补齐（sub 篡改拦截、失败告警降级）。
//
// 双地址设计（issuer_url + internal_url）：
//   - issuer_url 保留用户输入原样（含末尾斜杠），发现与验签的 issuer 校验逐字符
//     比对、永不放松——显式禁用 InsecureIssuerURLContext，双地址靠传输层改写；
//   - internal_url 仅 scheme://host[:port]（ValidateInternalURL 拒绝路径/query/
//     fragment），出站请求（discovery/token/jwks/userinfo）的 scheme+host 与 issuer
//     一致时经自定义 RoundTripper 改写为 internal_url；浏览器侧授权地址与
//     id_token.iss 仍是公网 issuer。
//
// FakeClient 供服务层与 HTTP 测试注入。
package oidc

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
	"golang.org/x/sync/singleflight"
)

// httpTimeout 后端访问 IdP 的统一超时（discovery/token/jwks/userinfo 全程）。
const httpTimeout = 10 * time.Second

// providerCacheLimit Provider 缓存容量上限：超限全清（身份源数量级远小于上限，
// 全清避免 LRU 复杂度；键随配置 UpdatedAt 变化，清空后自然回填最新配置）。
const providerCacheLimit = 64

// 协议层哨兵错误：服务层可 errors.Is 判别后映射业务错误码。
var (
	// ErrIssuerRequired 身份源未配置 issuer_url
	ErrIssuerRequired = errors.New("oidc: issuer_url 未配置")
	// ErrMissingIDToken 令牌端响应缺少 id_token
	ErrMissingIDToken = errors.New("oidc: token 响应缺少 id_token")
	// ErrNonceMismatch id_token nonce 与发起授权时的期望值不一致
	ErrNonceMismatch = errors.New("oidc: id_token nonce 与期望值不一致")
	// ErrUserInfoSubjectMismatch userinfo 返回的 sub 与 id_token sub 不一致（拦截令牌篡改）
	ErrUserInfoSubjectMismatch = errors.New("oidc: userinfo sub 与 id_token sub 不一致")
)

// ProviderConfig 一次协议调用的身份源配置快照。
type ProviderConfig struct {
	// CacheKey Provider 缓存键，调用方传 fmt.Sprintf("%d:%d", p.ID, p.UpdatedAt.UnixNano())——
	// 配置变更即自然失效；空串=跳过缓存每次重建
	CacheKey string
	// IssuerURL 标准 OIDC Issuer URL（保留用户输入原样，含末尾斜杠；iss 校验逐字符比对）
	IssuerURL string
	// InternalURL 可选后端内网访问地址（仅 scheme://host[:port]；空=与 IssuerURL 相同）
	InternalURL string
	// ClientID OAuth2 Client ID（id_token aud 校验基准）
	ClientID string
	// ClientSecret OAuth2 Client Secret（空串=Public Client。库行为如实说明：
	// oauth2 的 InHeader 探测首试无条件 SetBasicAuth——空密钥会发 base64(id:)；
	// 失败自动回落表单形态，表单侧跳过空密钥。对规范 IdP 两种形态均无副作用）
	ClientSecret string
	// Scopes 请求 scope（授权 URL 构造时强制补 openid）
	Scopes []string
	// InsecureSkipVerify 后端访问自签证书 IdP 时跳过 TLS 校验（仅影响后端出站传输）
	InsecureSkipVerify bool
}

// DiscoveryInfo 身份源发现结果（端点均为 IdP 宣称的原始地址，浏览器与后端共用）。
type DiscoveryInfo struct {
	Issuer                string
	AuthorizationEndpoint string
	TokenEndpoint         string
	JWKSURI               string
	UserInfoEndpoint      string
	Algorithms            []string
}

// Identity 登录身份（id_token claims 为准，缺项经 userinfo 补齐）。
type Identity struct {
	Subject           string
	PreferredUsername string
	Email             string
	EmailVerified     bool
	Name              string
	Picture           string
}

// Client OIDC 协议客户端契约：服务层唯一入口。
type Client interface {
	// Discover 发现身份源元数据（测试连接、登录页预检用）
	Discover(ctx context.Context, cfg ProviderConfig) (*DiscoveryInfo, error)
	// BuildAuthorizeURL 构造授权跳转地址（浏览器侧使用；codeChallenge 为 S256 挑战值，
	// 调用方经 oauth2.S256ChallengeFromVerifier(verifier) 生成）
	BuildAuthorizeURL(ctx context.Context, cfg ProviderConfig, redirectURI, state, nonce, codeChallenge string) (string, error)
	// ExchangeAndVerify 授权码交换 + id_token 验签 + nonce 比对 + claims 提取（必要时 userinfo 补齐）
	ExchangeAndVerify(ctx context.Context, cfg ProviderConfig, redirectURI, code, codeVerifier, expectedNonce string) (*Identity, error)
}

// client Client 的协议实现；*oidc.Provider 按 CacheKey 缓存（发现一次全程复用）。
type client struct {
	mu        sync.Mutex
	providers map[string]*cachedProvider
	// flight 同键并发未命中合并：冷启动同一身份源的并发请求只打一次发现，
	// 其余共享首个结果（发现是网络往返，合并省 IdP 压力与延迟毛刺）。
	flight singleflight.Group
}

// cachedProvider 缓存条目：Provider（内嵌 JWKS 拉取客户端）与其 HTTP 客户端绑定存储，
// 保证同一 CacheKey 下 token/jwks/userinfo 请求与发现期共用同一套传输改写配置。
type cachedProvider struct {
	provider *oidc.Provider
	http     *http.Client
}

// NewClient 创建协议客户端（缓存属实例私有，多身份源共享同一实例即可）。
func NewClient() Client {
	return &client{providers: make(map[string]*cachedProvider)}
}

// Discover 实现 Client。
func (c *client) Discover(ctx context.Context, cfg ProviderConfig) (*DiscoveryInfo, error) {
	p, _, err := c.load(ctx, cfg)
	if err != nil {
		return nil, err
	}
	var meta struct {
		Issuer      string   `json:"issuer"`
		AuthURL     string   `json:"authorization_endpoint"`
		TokenURL    string   `json:"token_endpoint"`
		JWKSURL     string   `json:"jwks_uri"`
		UserInfoURL string   `json:"userinfo_endpoint"`
		Algorithms  []string `json:"id_token_signing_alg_values_supported"`
	}
	if err := p.Claims(&meta); err != nil {
		return nil, fmt.Errorf("oidc: 解析 discovery 元数据失败: %w", err)
	}
	return &DiscoveryInfo{
		Issuer:                meta.Issuer,
		AuthorizationEndpoint: meta.AuthURL,
		TokenEndpoint:         meta.TokenURL,
		JWKSURI:               meta.JWKSURL,
		UserInfoEndpoint:      meta.UserInfoURL,
		Algorithms:            meta.Algorithms,
	}, nil
}

// BuildAuthorizeURL 实现 Client。
func (c *client) BuildAuthorizeURL(ctx context.Context, cfg ProviderConfig, redirectURI, state, nonce, codeChallenge string) (string, error) {
	p, _, err := c.load(ctx, cfg)
	if err != nil {
		return "", err
	}
	oc := &oauth2.Config{
		ClientID:    cfg.ClientID,
		Endpoint:    p.Endpoint(), // authorization_endpoint 以 Discovery 返回为准
		RedirectURL: redirectURI,
		Scopes:      ensureOpenIDScope(cfg.Scopes), // 后端强制确保 openid（无 openid 则不返回 id_token）
	}
	var opts []oauth2.AuthCodeOption
	if nonce != "" {
		opts = append(opts, oidc.Nonce(nonce))
	}
	if codeChallenge != "" {
		opts = append(opts,
			oauth2.SetAuthURLParam("code_challenge", codeChallenge),
			oauth2.SetAuthURLParam("code_challenge_method", "S256"),
		)
	}
	return oc.AuthCodeURL(state, opts...), nil
}

// ExchangeAndVerify 实现 Client。
func (c *client) ExchangeAndVerify(ctx context.Context, cfg ProviderConfig, redirectURI, code, codeVerifier, expectedNonce string) (*Identity, error) {
	p, hc, err := c.load(ctx, cfg)
	if err != nil {
		return nil, err
	}
	// ClientContext 的 context key 与 oauth2 共用：Exchange 与后续 userinfo 同走改写传输
	authCtx := oidc.ClientContext(ctx, hc)

	oc := &oauth2.Config{
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		Endpoint:     p.Endpoint(),
		RedirectURL:  redirectURI,
		// 鉴权风格由 oauth2 自动探测：首选 Basic 头（RFC 6749 §2.3.1），
		// 失败时按表单参数重试一次——成功交换只发一次请求
	}
	tok, err := oc.Exchange(authCtx, code, oauth2.VerifierOption(codeVerifier))
	if err != nil {
		return nil, fmt.Errorf("oidc: 授权码交换失败: %w", err)
	}
	rawIDToken, _ := tok.Extra("id_token").(string)
	if rawIDToken == "" {
		return nil, ErrMissingIDToken
	}

	// 验签 + iss/aud/exp 校验；SupportedSigningAlgs 留空=沿用 discovery 宣称的
	// 算法集（go-oidc 已过滤为自身支持集，空则回落 RS256）
	verifier := p.Verifier(&oidc.Config{ClientID: cfg.ClientID})
	idToken, err := verifier.Verify(authCtx, rawIDToken)
	if err != nil {
		return nil, fmt.Errorf("oidc: id_token 验证失败: %w", err)
	}
	// Verify 不查 nonce（go-oidc 语义），本层自行比对
	if idToken.Nonce != expectedNonce {
		return nil, fmt.Errorf("%w: 期望 %q 实际 %q", ErrNonceMismatch, expectedNonce, idToken.Nonce)
	}

	var claims struct {
		PreferredUsername string `json:"preferred_username"`
		Email             string `json:"email"`
		EmailVerified     bool   `json:"email_verified"`
		Name              string `json:"name"`
		Picture           string `json:"picture"`
	}
	if err := idToken.Claims(&claims); err != nil {
		return nil, fmt.Errorf("oidc: 解析 id_token claims 失败: %w", err)
	}
	identity := &Identity{
		Subject:           idToken.Subject,
		PreferredUsername: claims.PreferredUsername,
		Email:             claims.Email,
		EmailVerified:     claims.EmailVerified,
		Name:              claims.Name,
		Picture:           claims.Picture,
	}

	// profile claims 缺项时经 userinfo 补齐（部分 IdP 的 id_token 仅含 sub）
	if identity.PreferredUsername == "" || identity.Email == "" || identity.Name == "" {
		if err := fillMissingClaimsFromUserInfo(authCtx, p, tok.AccessToken, identity); err != nil {
			return nil, err
		}
	}
	return identity, nil
}

// fillMissingClaimsFromUserInfo 以 access token 调 /userinfo 补齐 identity 缺项。
// userinfo 失败（端点缺失/网络/5xx）告警降级：保留 id_token 已有 claims 不视为失败；
// 仅 sub 篡改视为失败（返回错误整次拦截）。
func fillMissingClaimsFromUserInfo(ctx context.Context, p *oidc.Provider, accessToken string, identity *Identity) error {
	ui, err := p.UserInfo(ctx, oauth2.StaticTokenSource(&oauth2.Token{AccessToken: accessToken}))
	if err != nil {
		// 降级路径：ctx 为请求链路真实 ctx，日志随链路
		slog.WarnContext(ctx, "oidc: userinfo 补齐失败，降级保留 id_token claims", "err", err)
		return nil
	}
	if ui.Subject != identity.Subject {
		return fmt.Errorf("%w: id_token sub=%q userinfo sub=%q", ErrUserInfoSubjectMismatch, identity.Subject, ui.Subject)
	}
	var claims struct {
		PreferredUsername string `json:"preferred_username"`
		Email             string `json:"email"`
		EmailVerified     bool   `json:"email_verified"`
		Name              string `json:"name"`
		Picture           string `json:"picture"`
	}
	if err := ui.Claims(&claims); err != nil {
		slog.WarnContext(ctx, "oidc: 解析 userinfo claims 失败，降级保留 id_token claims", "err", err)
		return nil
	}
	// 仅补缺不覆盖：id_token 经验签，已有 claim 比 userinfo 更权威
	if identity.PreferredUsername == "" {
		identity.PreferredUsername = claims.PreferredUsername
	}
	if identity.Email == "" {
		identity.Email = claims.Email
		identity.EmailVerified = claims.EmailVerified
	}
	if identity.Name == "" {
		identity.Name = claims.Name
	}
	if identity.Picture == "" {
		identity.Picture = claims.Picture
	}
	return nil
}

// load 取缓存的 Provider（键=cfg.CacheKey）；未命中时完成发现并缓存。
// 键空=不缓存直连发现；同键并发未命中经 singleflight 合并为一次发现。
func (c *client) load(ctx context.Context, cfg ProviderConfig) (*oidc.Provider, *http.Client, error) {
	if cfg.CacheKey != "" {
		c.mu.Lock()
		cached, ok := c.providers[cfg.CacheKey]
		c.mu.Unlock()
		if ok {
			return cached.provider, cached.http, nil
		}
		v, err, _ := c.flight.Do(cfg.CacheKey, func() (any, error) {
			p, hc, err := discoverProvider(ctx, cfg)
			if err != nil {
				return nil, err
			}
			c.cacheProvider(cfg.CacheKey, p, hc)
			return &cachedProvider{provider: p, http: hc}, nil
		})
		if err != nil {
			return nil, nil, err
		}
		entry := v.(*cachedProvider)
		return entry.provider, entry.http, nil
	}

	return c.discoverAndCache(ctx, cfg)
}

// discoverAndCache 完成发现并按容量上限落缓存（键空=不缓存）。
func (c *client) discoverAndCache(ctx context.Context, cfg ProviderConfig) (*oidc.Provider, *http.Client, error) {
	p, hc, err := discoverProvider(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}
	if cfg.CacheKey != "" {
		c.cacheProvider(cfg.CacheKey, p, hc)
	}
	return p, hc, nil
}

// cacheProvider 落缓存：超限全清（键含配置 UpdatedAt，旧键已随配置变更失效，
// 清空后按需回填）。
func (c *client) cacheProvider(key string, p *oidc.Provider, hc *http.Client) {
	c.mu.Lock()
	if len(c.providers) >= providerCacheLimit {
		c.providers = make(map[string]*cachedProvider)
	}
	c.providers[key] = &cachedProvider{provider: p, http: hc}
	c.mu.Unlock()
}

// discoverProvider 完成一次发现：构造 HTTP 客户端（改写传输 + 超时 + TLS）后
// 走标准 discovery 流程，issuer 逐字符精确校验。
func discoverProvider(ctx context.Context, cfg ProviderConfig) (*oidc.Provider, *http.Client, error) {
	if strings.TrimSpace(cfg.IssuerURL) == "" {
		return nil, nil, ErrIssuerRequired
	}
	hc, err := buildHTTPClient(cfg)
	if err != nil {
		return nil, nil, err
	}
	// issuer_url 原样传入（不剥末尾斜杠）：discovery 地址 TrimSuffix 后拼
	// well-known 路径，但 iss 校验按原样逐字符比对——配置与 IdP 宣称必须完全一致
	p, err := oidc.NewProvider(oidc.ClientContext(ctx, hc), cfg.IssuerURL)
	if err != nil {
		return nil, nil, fmt.Errorf("oidc: 身份源发现失败: %w", err)
	}
	return p, hc, nil
}

// buildHTTPClient 构造统一超时与传输的 HTTP 客户端：
// InsecureSkipVerify 时跳过证书校验；InternalURL 非空时挂改写传输。
func buildHTTPClient(cfg ProviderConfig) (*http.Client, error) {
	base := http.RoundTripper(http.DefaultTransport)
	if cfg.InsecureSkipVerify {
		// 自签证书 IdP：仅按配置显式跳过证书校验
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
		base = tr
	}
	if cfg.InternalURL == "" {
		// 无 internal_url 也要挂 base：InsecureSkipVerify 的 TLS 传输不能在此丢失
		return &http.Client{Timeout: httpTimeout, Transport: base}, nil
	}
	if err := ValidateInternalURL(cfg.InternalURL); err != nil {
		return nil, err
	}
	issuer, err := url.Parse(cfg.IssuerURL)
	if err != nil {
		return nil, fmt.Errorf("oidc: issuer_url 非法: %w", err)
	}
	internal, err := url.Parse(cfg.InternalURL)
	if err != nil {
		return nil, fmt.Errorf("oidc: internal_url 非法: %w", err)
	}
	return &http.Client{
		Timeout:   httpTimeout,
		Transport: &rewriteHostTransport{base: base, issuer: issuer, internal: internal},
	}, nil
}

// rewriteHostTransport 双地址改写传输：出站请求的 scheme+host 与 issuer 相同时，
// 克隆请求并把目标改写为 internal_url（保留 path/query），Host 头同步为内网目标。
// 其余请求（代理、其他域名）原样透传。
type rewriteHostTransport struct {
	base     http.RoundTripper
	issuer   *url.URL
	internal *url.URL
}

func (t *rewriteHostTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != t.issuer.Scheme || !strings.EqualFold(req.URL.Host, t.issuer.Host) {
		return t.base.RoundTrip(req)
	}
	// Clone 深拷贝 URL/Header：RoundTripper 契约禁止修改原请求
	out := req.Clone(req.Context())
	out.URL.Scheme = t.internal.Scheme
	out.URL.Host = t.internal.Host
	out.Host = t.internal.Host // Host 头跟随改写后的内网目标
	return t.base.RoundTrip(out)
}

// ensureOpenIDScope 复制 scopes 并强制包含 openid（直接改入参会污染调用方切片）。
func ensureOpenIDScope(scopes []string) []string {
	for _, s := range scopes {
		if s == "openid" {
			return scopes
		}
	}
	out := make([]string, 0, len(scopes)+1)
	out = append(out, scopes...)
	return append(out, "openid")
}

// ValidateInternalURL 校验 internal_url：仅允许空串（=与 issuer 相同）或
// 无路径/无 query/无 fragment 的 http/https scheme://host[:port]。
func ValidateInternalURL(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("oidc: internal_url 非法: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("oidc: internal_url 仅支持 http/https，实际 scheme %q", u.Scheme)
	}
	if u.Opaque != "" || u.Host == "" || u.User != nil {
		return fmt.Errorf("oidc: internal_url 须为 scheme://host[:port] 形态，实际 %q", raw)
	}
	// "/" 与无路径同义（仅主机形态），放行；其余路径拒绝
	if u.Path != "" && u.Path != "/" {
		return fmt.Errorf("oidc: internal_url 不允许携带路径，实际 %q", raw)
	}
	if u.RawQuery != "" {
		return fmt.Errorf("oidc: internal_url 不允许携带 query，实际 %q", raw)
	}
	if u.Fragment != "" || u.RawFragment != "" {
		return fmt.Errorf("oidc: internal_url 不允许携带 fragment，实际 %q", raw)
	}
	return nil
}
