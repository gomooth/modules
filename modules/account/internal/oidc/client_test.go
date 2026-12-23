package oidc

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	coreoidc "github.com/coreos/go-oidc/v3/oidc"
	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

// ---------------------------------------------------------------------------
// 测试基座：本地真实 OIDC IdP（httptest + RS256 真实签发）
// ---------------------------------------------------------------------------

const (
	testClientID     = "web-client"
	testClientSecret = "client-secret-123"
	testRedirectURI  = "https://app.example.test/auth/oidc/callback"
)

// fakeIdP 本地 OIDC 身份源：提供 /.well-known/openid-configuration、/jwks、/token、
// /userinfo 四端点，token 端真实签发 RS256 JWT 并强校验 PKCE S256。
// 可调字段一律经 setter/snapshot 存取（handler 在服务协程读，测试协程写）。
type fakeIdP struct {
	srv     *httptest.Server
	private *rsa.PrivateKey
	kid     string

	mu sync.Mutex
	// issuer discovery 宣称的 issuer 与全部端点前缀（可带末尾斜杠，可为不可达的公网地址）
	issuer string
	// codeChallenge 授权端登记的 S256 challenge；token 端按此强校验 code_verifier
	codeChallenge string
	// nonce 签入 id_token 的默认 nonce
	nonce string
	// claims 覆盖/追加的 id_token claims（iss/aud/exp/nonce 可被覆盖，用于构造坏 token）
	claims map[string]any
	// userInfoStatus /userinfo 返回状态码（0=200）
	userInfoStatus int
	// userInfoClaims /userinfo 返回的 claims（nil 时返回骨架）
	userInfoClaims map[string]any

	forms     []url.Values // /token 收到的表单（快照）
	authHeads []string     // /token 收到的 Authorization 头
	hits      []string     // 端点命中记录（path）
}

func newFakeIdP(t *testing.T, issuer string) *fakeIdP {
	return newFakeIdPOn(t, issuer, false)
}

// newFakeIdPOn 启动 IdP；useTLS 时用 httptest.NewTLSServer（自签证书，
// 供 InsecureSkipVerify 行为回归）。
func newFakeIdPOn(t *testing.T, issuer string, useTLS bool) *fakeIdP {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	idp := &fakeIdP{
		private: key,
		kid:     "test-key-1",
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", idp.handleDiscovery)
	mux.HandleFunc("/jwks", idp.handleJWKS)
	mux.HandleFunc("/token", idp.handleToken)
	mux.HandleFunc("/userinfo", idp.handleUserInfo)

	if useTLS {
		idp.srv = httptest.NewTLSServer(mux)
	} else {
		idp.srv = httptest.NewServer(mux)
	}
	if issuer == "" {
		// 未显式指定 issuer 时以 httptest 地址为准
		issuer = idp.srv.URL
	}
	idp.mu.Lock()
	idp.issuer = issuer
	idp.mu.Unlock()

	t.Cleanup(idp.srv.Close)
	return idp
}

func (p *fakeIdP) setIssuer(issuer string) { p.mu.Lock(); p.issuer = issuer; p.mu.Unlock() }
func (p *fakeIdP) setChallenge(challenge string) {
	p.mu.Lock()
	p.codeChallenge = challenge
	p.mu.Unlock()
}
func (p *fakeIdP) setNonce(nonce string) { p.mu.Lock(); p.nonce = nonce; p.mu.Unlock() }
func (p *fakeIdP) setClaims(claims map[string]any) {
	p.mu.Lock()
	p.claims = claims
	p.mu.Unlock()
}
func (p *fakeIdP) setUserInfo(status int, claims map[string]any) {
	p.mu.Lock()
	p.userInfoStatus = status
	p.userInfoClaims = claims
	p.mu.Unlock()
}

// snapshot 端点侧配置快照（handler 与测试协程跨协程读写，全部走锁）。
func (p *fakeIdP) snapshot() (issuer, codeChallenge, nonce string, claims map[string]any, uiStatus int, uiClaims map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.issuer, p.codeChallenge, p.nonce, p.claims, p.userInfoStatus, p.userInfoClaims
}

// urlJoin 以 issuer 为前缀拼端点地址（容忍末尾斜杠形态的 issuer）。
func (p *fakeIdP) urlJoin(issuer, path string) string {
	return strings.TrimSuffix(issuer, "/") + path
}

func (p *fakeIdP) record(path string, form url.Values, auth string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.hits = append(p.hits, path)
	if form != nil {
		p.forms = append(p.forms, form)
	}
	if auth != "" {
		p.authHeads = append(p.authHeads, auth)
	}
}

func (p *fakeIdP) hitCount(path string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, h := range p.hits {
		if h == path {
			n++
		}
	}
	return n
}

func (p *fakeIdP) handleDiscovery(w http.ResponseWriter, r *http.Request) {
	issuer, _, _, _, _, _ := p.snapshot()
	p.record("/.well-known/openid-configuration", nil, "")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"issuer":                                issuer,
		"authorization_endpoint":                p.urlJoin(issuer, "/authorize"),
		"token_endpoint":                        p.urlJoin(issuer, "/token"),
		"jwks_uri":                              p.urlJoin(issuer, "/jwks"),
		"userinfo_endpoint":                     p.urlJoin(issuer, "/userinfo"),
		"id_token_signing_alg_values_supported": []string{"RS256"},
	})
}

func (p *fakeIdP) handleJWKS(w http.ResponseWriter, r *http.Request) {
	p.record("/jwks", nil, "")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{
		Key:       &p.private.PublicKey,
		KeyID:     p.kid,
		Algorithm: string(jose.RS256),
		Use:       "sig",
	}}})
}

func (p *fakeIdP) handleToken(w http.ResponseWriter, r *http.Request) {
	_, challenge, _, _, _, _ := p.snapshot()
	_ = r.ParseForm()
	form := r.PostForm.Clone()
	p.record("/token", form, r.Header.Get("Authorization"))

	writeErr := func(code int, msg string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
	}
	if form.Get("grant_type") != "authorization_code" {
		writeErr(http.StatusBadRequest, "unsupported_grant_type")
		return
	}
	// PKCE S256 强校验：S256(code_verifier) 必须命中授权端登记的 challenge
	sum := sha256.Sum256([]byte(form.Get("code_verifier")))
	if base64.RawURLEncoding.EncodeToString(sum[:]) != challenge {
		writeErr(http.StatusUnauthorized, "invalid_grant")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": "at-test-1",
		"token_type":   "Bearer",
		"expires_in":   3600,
		"id_token":     p.signIDToken(),
	})
}

// signIDToken 按当前配置真实签发 RS256 JWT：
// iss/aud/exp/iat/nonce 走默认骨架，claims 字段逐项覆盖（可构造坏 token）。
func (p *fakeIdP) signIDToken() string {
	issuer, _, nonce, claims, _, _ := p.snapshot()
	now := time.Now()
	payload := map[string]any{
		"iss": issuer,
		"aud": testClientID,
		"exp": now.Add(5 * time.Minute).Unix(),
		"iat": now.Unix(),
	}
	if nonce != "" {
		payload["nonce"] = nonce
	}
	for k, v := range claims {
		payload[k] = v
	}

	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: p.private},
		&jose.SignerOptions{ExtraHeaders: map[jose.HeaderKey]any{"kid": p.kid}})
	if err != nil {
		return ""
	}
	token, err := jwt.Signed(signer).Claims(payload).Serialize()
	if err != nil {
		return ""
	}
	return token
}

func (p *fakeIdP) handleUserInfo(w http.ResponseWriter, r *http.Request) {
	_, _, _, _, uiStatus, uiClaims := p.snapshot()
	p.record("/userinfo", nil, "")
	if uiStatus != 0 {
		w.WriteHeader(uiStatus)
		return
	}
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	claims := uiClaims
	if claims == nil {
		claims = map[string]any{"sub": "sub-userinfo"}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(claims)
}

// fullProfileClaims 完整 profile claims（id_token 自带，无需 userinfo 补齐）。
func fullProfileClaims(sub string) map[string]any {
	return map[string]any{
		"sub":                sub,
		"preferred_username": "jane",
		"email":              "jane@example.test",
		"email_verified":     true,
		"name":               "Jane Doe",
		"picture":            "https://cdn.example.test/jane.png",
	}
}

// newTestConfig 协议客户端测试配置（CacheKey 模拟调用方 "id:UpdatedAt" 键形态）。
func newTestConfig(cacheKey, issuerURL string) ProviderConfig {
	return ProviderConfig{
		CacheKey:     cacheKey,
		IssuerURL:    issuerURL,
		ClientID:     testClientID,
		ClientSecret: testClientSecret,
		Scopes:       []string{"openid", "profile", "email"},
	}
}

// ---------------------------------------------------------------------------
// 用例 1：Discover + BuildAuthorizeURL + ExchangeAndVerify 快乐路径
// ---------------------------------------------------------------------------

func TestClientDiscoverAndExchangeHappyPath(t *testing.T) {
	idp := newFakeIdP(t, "")
	idp.setNonce("nonce-abc")
	idp.setClaims(fullProfileClaims("sub-user-1"))

	verifier := oauth2.GenerateVerifier()
	challenge := oauth2.S256ChallengeFromVerifier(verifier)
	idp.setChallenge(challenge)

	cfg := newTestConfig("p1", idp.srv.URL)
	cli := NewClient()
	ctx := context.Background()

	// Discover：元数据与 issuer 逐字符一致
	disc, err := cli.Discover(ctx, cfg)
	require.NoError(t, err)
	assert.Equal(t, idp.srv.URL, disc.Issuer)
	assert.Equal(t, idp.srv.URL+"/authorize", disc.AuthorizationEndpoint)
	assert.Equal(t, idp.srv.URL+"/token", disc.TokenEndpoint)
	assert.Equal(t, idp.srv.URL+"/jwks", disc.JWKSURI)
	assert.Equal(t, idp.srv.URL+"/userinfo", disc.UserInfoEndpoint)
	assert.Contains(t, disc.Algorithms, "RS256")

	// BuildAuthorizeURL：授权地址以 Discovery 返回为准，PKCE S256 + nonce 齐备
	authURL, err := cli.BuildAuthorizeURL(ctx, cfg, testRedirectURI, "state-xyz", "nonce-abc", challenge)
	require.NoError(t, err)
	u, err := url.Parse(authURL)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(authURL, idp.srv.URL+"/authorize"), "授权地址应为 IdP 宣称的 authorization_endpoint")
	q := u.Query()
	assert.Equal(t, "code", q.Get("response_type"))
	assert.Equal(t, testClientID, q.Get("client_id"))
	assert.Equal(t, testRedirectURI, q.Get("redirect_uri"))
	assert.Equal(t, "state-xyz", q.Get("state"))
	assert.Equal(t, "nonce-abc", q.Get("nonce"))
	assert.Equal(t, challenge, q.Get("code_challenge"))
	assert.Equal(t, "S256", q.Get("code_challenge_method"))
	assert.Contains(t, q.Get("scope"), "openid")

	// ExchangeAndVerify：验签 + iss/aud/exp + nonce 比对 + 全量 claims 提取
	identity, err := cli.ExchangeAndVerify(ctx, cfg, testRedirectURI, "auth-code-1", verifier, "nonce-abc")
	require.NoError(t, err)
	assert.Equal(t, "sub-user-1", identity.Subject)
	assert.Equal(t, "jane", identity.PreferredUsername)
	assert.Equal(t, "jane@example.test", identity.Email)
	assert.True(t, identity.EmailVerified)
	assert.Equal(t, "Jane Doe", identity.Name)
	assert.Equal(t, "https://cdn.example.test/jane.png", identity.Picture)

	// token 端收到的请求：PKCE verifier 原样上送 + client secret 走 Basic 认证
	require.Len(t, idp.forms, 1)
	assert.Equal(t, "authorization_code", idp.forms[0].Get("grant_type"))
	assert.Equal(t, "auth-code-1", idp.forms[0].Get("code"))
	assert.Equal(t, testRedirectURI, idp.forms[0].Get("redirect_uri"))
	assert.Equal(t, verifier, idp.forms[0].Get("code_verifier"))
	require.Len(t, idp.authHeads, 1)
	assert.True(t, strings.HasPrefix(idp.authHeads[0], "Basic "), "client secret 应走 Basic 认证")

	// PKCE 负例：错 verifier 被 IdP token 端拒绝（服务端 invalid_grant）；
	// oauth2 鉴权风格自动探测：失败交换先 Basic 后表单各试一次（同一 verifier）
	_, err = cli.ExchangeAndVerify(ctx, cfg, testRedirectURI, "auth-code-2", oauth2.GenerateVerifier(), "nonce-abc")
	require.Error(t, err, "错误 verifier 应被 token 端 PKCE 校验拒绝")
	assert.Contains(t, err.Error(), "invalid_grant")
	require.Len(t, idp.forms, 3)
	assert.Equal(t, idp.forms[1].Get("code_verifier"), idp.forms[2].Get("code_verifier"))
	assert.Empty(t, idp.forms[1].Get("client_secret"), "探测首试走 Basic 头，表单不带密钥")
	assert.Equal(t, testClientSecret, idp.forms[2].Get("client_secret"), "重试按表单参数携带密钥")
	assert.Len(t, idp.authHeads, 2, "Basic 头认证两次（首次交换 + 探测首试）")

	// Provider 缓存生效：Discover/BuildAuthorizeURL/ExchangeAndVerify 全程仅一次 discovery 请求
	assert.Equal(t, 1, idp.hitCount("/.well-known/openid-configuration"))
}

// ---------------------------------------------------------------------------
// 用例 2：issuer 末尾斜杠保留（精确匹配，永不放松）
// ---------------------------------------------------------------------------

func TestClientIssuerTrailingSlashPreserved(t *testing.T) {
	idp := newFakeIdP(t, "")
	idp.setIssuer(idp.srv.URL + "/") // IdP 宣称的 issuer 带末尾斜杠
	idp.setNonce("nonce-slash")
	idp.setClaims(fullProfileClaims("sub-slash"))

	verifier := oauth2.GenerateVerifier()
	idp.setChallenge(oauth2.S256ChallengeFromVerifier(verifier))
	ctx := context.Background()

	// 带末尾斜杠配置：与 IdP 宣称逐字符一致，Discover 与 ExchangeAndVerify 均通过
	cfg := newTestConfig("p2:1", idp.srv.URL+"/")
	cli := NewClient()

	disc, err := cli.Discover(ctx, cfg)
	require.NoError(t, err)
	assert.Equal(t, idp.srv.URL+"/", disc.Issuer, "issuer 保留用户输入原样（末尾斜杠不剥离）")

	identity, err := cli.ExchangeAndVerify(ctx, cfg, testRedirectURI, "auth-code-slash", verifier, "nonce-slash")
	require.NoError(t, err)
	assert.Equal(t, "sub-slash", identity.Subject)

	// 去掉末尾斜杠：与 IdP 宣称不一致，精确拒绝（IssuerMismatchError）
	cfgNoSlash := newTestConfig("p2:2", idp.srv.URL)
	_, err = cli.Discover(ctx, cfgNoSlash)
	require.Error(t, err)
	var mismatch *coreoidc.IssuerMismatchError
	require.ErrorAs(t, err, &mismatch)
	assert.Equal(t, idp.srv.URL, mismatch.Provided)
	assert.Equal(t, idp.srv.URL+"/", mismatch.Discovered)

	_, err = cli.ExchangeAndVerify(ctx, cfgNoSlash, testRedirectURI, "auth-code-slash", verifier, "nonce-slash")
	require.Error(t, err, "issuer 不一致时交换同样被拒")
	var mismatch2 *coreoidc.IssuerMismatchError
	require.ErrorAs(t, err, &mismatch2, "交换侧同样精确拒绝（非 nonce 误报）")
	assert.Equal(t, idp.srv.URL, mismatch2.Provided)
}

// ---------------------------------------------------------------------------
// 用例 3：坏 nonce / 坏 aud / 过期 exp 全部被拒
// ---------------------------------------------------------------------------

func TestClientRejectsBadNonceAndBadAudienceAndExpired(t *testing.T) {
	idp := newFakeIdP(t, "")
	idp.setNonce("nonce-ok")

	verifier := oauth2.GenerateVerifier()
	idp.setChallenge(oauth2.S256ChallengeFromVerifier(verifier))
	cfg := newTestConfig("p3", idp.srv.URL)
	cli := NewClient()
	ctx := context.Background()

	// 坏 nonce：id_token nonce 与期望不一致（Verify 不查 nonce，由本层比对拦截）
	idp.setClaims(map[string]any{"sub": "sub-3", "nonce": "nonce-evil"})
	_, err := cli.ExchangeAndVerify(ctx, cfg, testRedirectURI, "code-3a", verifier, "nonce-ok")
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrNonceMismatch)

	// 坏 aud：aud 不含本 client，验签阶段拒绝（先于 nonce 比对，非 ErrNonceMismatch）
	idp.setClaims(map[string]any{"sub": "sub-3", "aud": "other-client"})
	_, err = cli.ExchangeAndVerify(ctx, cfg, testRedirectURI, "code-3b", verifier, "nonce-ok")
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrNonceMismatch)
	assert.Contains(t, err.Error(), "expected audience")

	// 过期 exp：验签阶段拒绝（TokenExpiredError）
	idp.setClaims(map[string]any{"sub": "sub-3", "exp": time.Now().Add(-time.Minute).Unix()})
	_, err = cli.ExchangeAndVerify(ctx, cfg, testRedirectURI, "code-3c", verifier, "nonce-ok")
	require.Error(t, err)
	var expired *coreoidc.TokenExpiredError
	require.ErrorAs(t, err, &expired)
}

// ---------------------------------------------------------------------------
// 用例 4：internal_url 仅改写出站传输，公网地址与 issuer 校验永不放松
// ---------------------------------------------------------------------------

func TestClientInternalURLRewritesTransportOnly(t *testing.T) {
	// ValidateInternalURL：仅允许空串或 scheme://host[:port]
	require.NoError(t, ValidateInternalURL(""))
	require.NoError(t, ValidateInternalURL("http://gitea:3000"))
	require.NoError(t, ValidateInternalURL("https://idp.internal:8443"))
	assert.Error(t, ValidateInternalURL("http://gitea:3000/sub"), "带路径应拒绝")
	assert.Error(t, ValidateInternalURL("http://gitea:3000?x=1"), "带 query 应拒绝")
	assert.Error(t, ValidateInternalURL("http://gitea:3000#frag"), "带 fragment 应拒绝")
	assert.Error(t, ValidateInternalURL("ftp://gitea:3000"), "非 http/https 应拒绝")

	// IdP 实际监听内网地址，对外宣称公网 issuer 与全部公网端点
	idp := newFakeIdP(t, "http://public-idp.example.test:3300")
	idp.setNonce("nonce-rew")
	idp.setClaims(fullProfileClaims("sub-rew"))

	verifier := oauth2.GenerateVerifier()
	challenge := oauth2.S256ChallengeFromVerifier(verifier)
	idp.setChallenge(challenge)

	cfg := newTestConfig("p4", idp.issuer)
	cfg.InternalURL = idp.srv.URL
	cli := NewClient()
	ctx := context.Background()

	// Discover 经改写传输到达内网 IdP，返回的端点保持公网地址
	disc, err := cli.Discover(ctx, cfg)
	require.NoError(t, err)
	assert.Equal(t, "http://public-idp.example.test:3300", disc.Issuer)
	assert.Equal(t, "http://public-idp.example.test:3300/authorize", disc.AuthorizationEndpoint)

	// BuildAuthorizeURL 保留公网地址（浏览器侧）
	authURL, err := cli.BuildAuthorizeURL(ctx, cfg, testRedirectURI, "state-rew", "nonce-rew", challenge)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(authURL, "http://public-idp.example.test:3300/authorize"))

	// ExchangeAndVerify 经改写传输完成（公网地址不可达，成功即证明确实改写）
	identity, err := cli.ExchangeAndVerify(ctx, cfg, testRedirectURI, "code-rew", verifier, "nonce-rew")
	require.NoError(t, err)
	assert.Equal(t, "sub-rew", identity.Subject)

	// 改写只动传输层：discovery/token/jwks 均命中内网 IdP
	assert.Equal(t, 1, idp.hitCount("/.well-known/openid-configuration"))
	assert.Equal(t, 1, idp.hitCount("/token"))
	assert.Equal(t, 1, idp.hitCount("/jwks"))

	// userinfo 补齐同样经改写传输：id_token 缺 profile claims 时自动调 /userinfo，
	// 命中内网 IdP（证明 UserInfo 与交换共用同一 hc 的改写传输）
	idp.setClaims(map[string]any{"sub": "sub-rew"}) // iss/aud/exp/nonce 回落默认骨架
	idp.setUserInfo(0, map[string]any{"sub": "sub-rew", "preferred_username": "jane-rew"})
	identity2, err := cli.ExchangeAndVerify(ctx, cfg, testRedirectURI, "code-rew-ui", verifier, "nonce-rew")
	require.NoError(t, err)
	assert.Equal(t, "sub-rew", identity2.Subject)
	assert.Equal(t, "jane-rew", identity2.PreferredUsername)
	assert.Equal(t, 1, idp.hitCount("/userinfo"))

	// issuer 校验永不放松：id_token.iss 改成内网地址即拒绝（传输改写≠校验放松）
	idp.setClaims(map[string]any{"sub": "sub-rew", "iss": idp.srv.URL})
	_, err = cli.ExchangeAndVerify(ctx, cfg, testRedirectURI, "code-rew-iss", verifier, "nonce-rew")
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrNonceMismatch)
	assert.Contains(t, err.Error(), "different provider", "iss 改写为内网地址应被精确拒绝")
}

// ---------------------------------------------------------------------------
// 用例 4b：InsecureSkipVerify 在未配 internal_url 时同样生效（早退分支不丢传输）
// ---------------------------------------------------------------------------

func TestClientInsecureSkipVerifyAppliesWithoutInternalURL(t *testing.T) {
	// 自签证书 TLS IdP（httptest.NewTLSServer），不配 InternalURL
	idp := newFakeIdPOn(t, "", true)
	idp.setNonce("nonce-tls")
	idp.setClaims(fullProfileClaims("sub-tls"))

	verifier := oauth2.GenerateVerifier()
	idp.setChallenge(oauth2.S256ChallengeFromVerifier(verifier))
	ctx := context.Background()

	// 不跳过校验：自签证书被拒（证明证书确实是自签、跳过校验有意义）
	cli := NewClient()
	cfgNoSkip := newTestConfig("p6:noskip", idp.srv.URL)
	_, err := cli.Discover(ctx, cfgNoSkip)
	require.Error(t, err, "默认校验应拒绝自签证书")
	assert.Contains(t, err.Error(), "x509")

	// InsecureSkipVerify=true：早退分支保留 TLS 传输，发现+交换完整走通
	cfg := newTestConfig("p6", idp.srv.URL)
	cfg.InsecureSkipVerify = true

	disc, err := cli.Discover(ctx, cfg)
	require.NoError(t, err)
	assert.Equal(t, idp.srv.URL, disc.Issuer)

	identity, err := cli.ExchangeAndVerify(ctx, cfg, testRedirectURI, "code-tls", verifier, "nonce-tls")
	require.NoError(t, err)
	assert.Equal(t, "sub-tls", identity.Subject)
	assert.Equal(t, "jane", identity.PreferredUsername)
}

// ---------------------------------------------------------------------------
// 用例 5：userinfo 补齐 / sub 篡改拦截 / 500 告警降级
// ---------------------------------------------------------------------------

func TestClientUserInfoFallbackAndSubMismatch(t *testing.T) {
	ctx := context.Background()
	runExchange := func(t *testing.T, setup func(*fakeIdP)) (*Identity, error) {
		t.Helper()
		idp := newFakeIdP(t, "")
		idp.setNonce("nonce-ui")
		idp.setClaims(map[string]any{"sub": "sub-ui"}) // id_token 仅含 sub
		verifier := oauth2.GenerateVerifier()
		idp.setChallenge(oauth2.S256ChallengeFromVerifier(verifier))
		if setup != nil {
			setup(idp)
		}
		cfg := newTestConfig("p5", idp.srv.URL)
		cli := NewClient()
		return cli.ExchangeAndVerify(ctx, cfg, testRedirectURI, "code-ui", verifier, "nonce-ui")
	}

	// 补齐：id_token 缺 profile claims 时自动调 /userinfo 补全
	identity, err := runExchange(t, func(idp *fakeIdP) {
		idp.setUserInfo(0, fullProfileClaims("sub-ui"))
	})
	require.NoError(t, err)
	assert.Equal(t, "sub-ui", identity.Subject)
	assert.Equal(t, "jane", identity.PreferredUsername)
	assert.Equal(t, "jane@example.test", identity.Email)
	assert.True(t, identity.EmailVerified)
	assert.Equal(t, "Jane Doe", identity.Name)
	assert.Equal(t, "https://cdn.example.test/jane.png", identity.Picture)

	// sub 篡改：userinfo 返回不同 sub，整次交换失败拦截
	_, err = runExchange(t, func(idp *fakeIdP) {
		idp.setUserInfo(0, fullProfileClaims("someone-else"))
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrUserInfoSubjectMismatch)

	// 500 降级：userinfo 失败告警后保留 id_token 已有 claims，不报错
	identity, err = runExchange(t, func(idp *fakeIdP) {
		idp.setUserInfo(http.StatusInternalServerError, nil)
	})
	require.NoError(t, err)
	require.NotNil(t, identity)
	assert.Equal(t, "sub-ui", identity.Subject)
	assert.Empty(t, identity.PreferredUsername)
	assert.Empty(t, identity.Email)
	assert.False(t, identity.EmailVerified)
}

// ---------------------------------------------------------------------------
// Fake 替身契约：结果预设 + 调用留痕
// ---------------------------------------------------------------------------

func TestFakeClientRecordsCallsAndReturnsPreset(t *testing.T) {
	cfg := newTestConfig("fake:1", "https://idp.example.test")
	fake := &FakeClient{
		DiscoverVal:  &DiscoveryInfo{Issuer: "https://idp.example.test"},
		AuthorizeURL: "https://idp.example.test/authorize?a=1",
		IdentityVal:  &Identity{Subject: "sub-fake", Email: "fake@example.test"},
	}
	var cli Client = fake
	ctx := context.Background()

	disc, err := cli.Discover(ctx, cfg)
	require.NoError(t, err)
	assert.Equal(t, "https://idp.example.test", disc.Issuer)

	authURL, err := cli.BuildAuthorizeURL(ctx, cfg, testRedirectURI, "state", "nonce", "challenge")
	require.NoError(t, err)
	assert.Equal(t, "https://idp.example.test/authorize?a=1", authURL)

	identity, err := cli.ExchangeAndVerify(ctx, cfg, testRedirectURI, "code", "verifier", "nonce")
	require.NoError(t, err)
	assert.Equal(t, "sub-fake", identity.Subject)

	// 调用留痕完整
	require.Len(t, fake.DiscoverCalls, 1)
	assert.Equal(t, cfg, fake.DiscoverCalls[0].Cfg)
	require.Len(t, fake.AuthorizeCalls, 1)
	assert.Equal(t, "state", fake.AuthorizeCalls[0].State)
	require.Len(t, fake.ExchangeCalls, 1)
	assert.Equal(t, "verifier", fake.ExchangeCalls[0].CodeVerifier)

	// 错误预设原样透传
	fake.DiscoverErr = errFakeBoom
	_, err = cli.Discover(ctx, cfg)
	assert.ErrorIs(t, err, errFakeBoom)
	fake.IdentityErr = errFakeBoom
	_, err = cli.ExchangeAndVerify(ctx, cfg, testRedirectURI, "code", "verifier", "nonce")
	assert.ErrorIs(t, err, errFakeBoom)
}

var errFakeBoom = assert.AnError

// TestClientConcurrentSameKeySingleDiscovery 同键并发冷启动只打一次发现：
// N 个 goroutine 同时以同一 CacheKey 冷启动，假 IdP 的发现端点计数恰 1，
// 全部调用方拿到同一份发现结果（singleflight 合并；失败不缓存——下一轮重试）。
func TestClientConcurrentSameKeySingleDiscovery(t *testing.T) {
	var discoveryCalls int32
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&discoveryCalls, 1)
		w.Header().Set("Content-Type", "application/json")
		iss := "http://" + r.Host
		_, _ = fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":"%s/auth","token_endpoint":"%s/token","jwks_uri":"%s/jwks","id_token_signing_alg_values_supported":["RS256"]}`,
			iss, iss, iss, iss)
	})
	idp := httptest.NewServer(mux)
	t.Cleanup(idp.Close)

	ctx := context.Background()
	cli := NewClient()
	cfg := ProviderConfig{
		CacheKey:  "7:1700000000",
		IssuerURL: idp.URL,
		ClientID:  testClientID,
		Scopes:    []string{"openid"},
	}

	const goroutines = 12
	firsts := make([]*DiscoveryInfo, goroutines)
	errs := make([]error, goroutines)
	var wg sync.WaitGroup
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			firsts[slot], errs[slot] = cli.Discover(ctx, cfg)
		}(i)
	}
	wg.Wait()

	for i := range errs {
		require.NoError(t, errs[i])
		require.NotNil(t, firsts[i])
		assert.Equal(t, idp.URL, firsts[i].Issuer)
	}
	assert.EqualValues(t, 1, atomic.LoadInt32(&discoveryCalls),
		"同键并发冷启动须合并为一次发现请求")

	// 热路径零发现：缓存命中不再触达 IdP
	_, err := cli.Discover(ctx, cfg)
	require.NoError(t, err)
	assert.EqualValues(t, 1, atomic.LoadInt32(&discoveryCalls))
}
