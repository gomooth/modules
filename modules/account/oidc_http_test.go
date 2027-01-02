package account

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gomooth/mq"
	"github.com/gomooth/pkg/http/httpcontext"
	"github.com/gomooth/pkg/http/jwt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/mqhelper"
	"server-api/internal/secrets"
	"server-api/modules/account/adminapi"
	"server-api/modules/account/internal/helper"
	"server-api/modules/account/internal/model"
	oidc "server-api/modules/account/internal/oidc"
	svc "server-api/modules/account/internal/service/admin/oidc"
	"server-api/shared/audit"
)

// withOIDCEnabled 内存态翻转 OIDC 门控为开启（登记→解析→读取的接线环由
// TestOIDCModuleConfigWiredViaRegister 经真实 config.Load 守护；面路由挂载
// 期读同一内存态，翻转即生效）。双起点还原：本机 config.toml 无 [modules.*]
// 段（Modules nil，须先建表项），CI/fresh-clone 经 example 回退 Modules 非 nil
// 且已有 account 表项（记原值，有则还原、无则删键）——两种起点都不可假设。
// 改 config.Current() 进程态：调用方不得 t.Parallel（同包用例约定）。
func withOIDCEnabled(t *testing.T) {
	t.Helper()

	cfg := config.Current()
	saved := cfg.Modules
	if saved == nil {
		cfg.Modules = map[string]config.ModuleConfig{}
		t.Cleanup(func() { cfg.Modules = saved })
	} else {
		mc, had := saved["account"]
		t.Cleanup(func() {
			if had {
				cfg.Modules["account"] = mc
			} else {
				delete(cfg.Modules, "account")
			}
		})
	}

	mc := cfg.Modules["account"] // nil 起点为零值、非 nil 起点保留 DBConnect
	mc.Config = helper.ModuleConfig{OIDC: helper.OIDCConfig{Enabled: true}}
	cfg.Modules["account"] = mc
}

// OIDC 管理端路由的全链路 HTTP 集成测试：挂面壳完整装配（adminapi.Register，
// root 包既有 harness——HttpContext 协议级上下文 + 面路由），验证真实中间件
// 链——RESTFul 内容协商与豁免放行、公开组仅 IP 级限流、受保护组 AdminGuard
// ——而非 handler 直调。

// oidcFlowServer 一台挂管理面壳的测试服务。前置：Redis 未启用即 skip（state
// 存取与会话签发的核心行为无法测，组件未启用是生产语义，组件启用环境跑真断言）；
// 端口面级限流关停（[server.admin].rate_limit 门控每请求读，挂载期限额随之失活
// ——OIDC 公开组 IP 级与登录组两级限流共用此门，关掉防跨用例预算互耗；限流
// 机制本身由 middleware 包与 login_rate_limit_test 覆盖）；门控翻转开启 + 模块
// 迁移幂等先跑（基线含 OIDC 两表就位，先例 guard_flow_test 的迁移幂等）。
func oidcFlowServer(t *testing.T) *httptest.Server {
	t.Helper()

	// fresh-clone sqlite 开箱形态 redis 未启用：state 存取与会话签发的核心
	// 行为无法测（组件未启用是生产语义），该形态 skip——组件启用环境跑真断言
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用（sqlite 开箱形态）——本用例需状态/会话 store")
	}

	// 端口面级限流关停（[server.admin].rate_limit 门控每请求读，挂载期限额
	// 随之失活）：OIDC 公开组 IP 级与登录组两级限流共用此门，关掉防跨用例
	// 预算互耗；限流机制本身由 middleware 包与 login_rate_limit_test 覆盖
	section := &config.Current().Server.Admin.RateLimit
	savedEnabled := section.Enabled
	disabled := false
	section.Enabled = &disabled
	t.Cleanup(func() { section.Enabled = savedEnabled })
	flushLoginRateLimitKeys(t)

	// 门控开启 + 模块表就位（迁移幂等：基线 + OIDC 两张表）
	withOIDCEnabled(t)
	require.NoError(t, migrate(context.Background()))

	return flowServer(t, adminapi.Register)
}

// oidcHTTPDo 真实 HTTP 请求（token 空=不带 Authorization 头；body 空=无请求体
// ——flowSend 薄包装，读出响应体供断言）。
func oidcHTTPDo(t *testing.T, srv *httptest.Server, method, path, token, body string) (int, []byte) {
	t.Helper()

	resp := flowSend(t, srv, method, token, path, body)
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, raw
}

// oidcHTTPUser 建好的测试用户按账号取回（createGuardFlowUser 不回值）。
func oidcHTTPUser(t *testing.T, account string) *model.User {
	t.Helper()

	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	var u model.User
	require.NoError(t, db.Where("account = ?", account).First(&u).Error)
	return &u
}

// oidcHTTPCreateProvider 直建启用身份源行（用后清理，含软删）。
func oidcHTTPCreateProvider(t *testing.T, name string, mutate func(*model.OIDCProvider)) *model.OIDCProvider {
	t.Helper()

	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	p := &model.OIDCProvider{
		Name:        name,
		DisplayName: name + " 显示名",
		IssuerURL:   "https://idp.example.test/realms/main",
		ClientID:    "client-id-" + name,
		Enabled:     true,
	}
	if mutate != nil {
		mutate(p)
	}
	require.NoError(t, db.Create(p).Error)
	t.Cleanup(func() {
		db.Unscoped().Where("id = ?", p.ID).Delete(&model.OIDCProvider{})
	})
	return p
}

// oidcHTTPBindCount 统计 (身份源, 用户) 名下绑定行数。
func oidcHTTPBindCount(t *testing.T, providerID, userID uint) int64 {
	t.Helper()

	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	var n int64
	require.NoError(t, db.Model(&model.OIDCAccountBind{}).
		Where("provider_id = ? AND user_id = ?", providerID, userID).Count(&n).Error)
	return n
}

// oidcHTTPInjectFakeClient 协议客户端工厂换测试替身（用例结束还原，先例
// 同名 service 包 injectClient——ClientFactory 为导出变量，跨包可换）。
func oidcHTTPInjectFakeClient(t *testing.T, fake *oidc.FakeClient) {
	t.Helper()

	saved := svc.ClientFactory
	svc.ClientFactory = func() oidc.Client { return fake }
	t.Cleanup(func() { svc.ClientFactory = saved })
}

// oidcHTTPExpiredToken 过期 admin 面 access token：builder 段正时长、token 段
// SetDuration 负值制造过期（builder 的 WithExpiration 仅接受正值，先例
// helper 包 parser_test.go）。
func oidcHTTPExpiredToken(t *testing.T, user *model.User) string {
	t.Helper()

	b := jwt.NewTokenBuilder([]byte(global.Config().App.Secret), httpcontext.User{
		ID:      user.ID,
		Account: user.Account,
		Name:    user.Nickname,
		Roles:   []httpcontext.IRole{RoleSuper},
	}).
		WithIssuer(global.Config().App.ID).
		WithExtendData("face", "admin").
		WithExpiration(time.Hour)
	tk, err := b.Build()
	require.NoError(t, err)
	tk.SetDuration(-time.Minute)
	tokenStr, err := tk.ToString(t.Context())
	require.NoError(t, err)
	return tokenStr
}

// oidcHTTPStateExists 直查主 Redis 上的授权状态键（state 键空间契约见
// service/admin/oidc/state.go 的 stateKeyPrefix）。
func oidcHTTPStateExists(t *testing.T, state string) bool {
	t.Helper()

	client, err := global.Redis().Get(global.RedisDefault)
	require.NoError(t, err)
	n, err := client.Exists(context.Background(), "oidc:state:"+state).Result()
	require.NoError(t, err)
	return n > 0
}

// oidcHTTPStateFromFake 取最近一次发起授权记录的 state（FakeClient 留痕
// BuildAuthorizeURL 入参——预设授权地址是静态串，state 不经响应地址携带，
// 先例 service 包 authorizeLoginForTest 的调用留痕取法）。
func oidcHTTPStateFromFake(t *testing.T, fake *oidc.FakeClient) string {
	t.Helper()

	require.NotEmpty(t, fake.AuthorizeCalls, "应已发起授权")
	state := fake.AuthorizeCalls[len(fake.AuthorizeCalls)-1].State
	require.NotEmpty(t, state, "发起授权应生成 state")
	return state
}

// TestOIDCHTTPPublicAndAdminGuard 公开 3 条免鉴权可达、受保护 12 条无 Bearer
// 一律 401；直连探针钉住回调的内容协商豁免（Accept: text/html 浏览器直连
// 抵达 handler，对照公开摘要被协商件拦下——豁免登记唯一的 HTTP 级证据）；
// 正向段走合法 Bearer 创建身份源 + 详情读回（密钥只出布尔）。
func TestOIDCHTTPPublicAndAdminGuard(t *testing.T) {
	srv := oidcFlowServer(t)
	provider := oidcHTTPCreateProvider(t, "oidc-http-guard", nil)
	pid := fmt.Sprintf("%d", provider.ID)

	// SECTION: 公开组 3 条：无 Bearer 可达

	// 公开身份源摘要
	code, raw := oidcHTTPDo(t, srv, http.MethodGet, "/admin/account/oidc/providers/public", "", "")
	require.Equal(t, http.StatusOK, code, "公开摘要应免鉴权可达，响应体：%s", raw)
	assert.Contains(t, string(raw), provider.Name, "公开摘要应含启用身份源标识名")
	assert.NotContains(t, string(raw), "clientId", "公开摘要永不返回配置细节")

	// 发起登录授权（回调地址与请求 Host 同站：httptest 服务器自指）；
	// 协议客户端换测试替身（默认工厂会对身份源做真实 Discovery，测试环境不可达）
	fake := &oidc.FakeClient{AuthorizeURL: "https://idp.example.test/authorize?x=1"}
	oidcHTTPInjectFakeClient(t, fake)
	redirectURI := srv.URL + "/auth/oidc/callback"
	code, raw = oidcHTTPDo(t, srv, http.MethodPost, "/admin/account/oidc/providers/"+pid+"/authorize", "",
		`{"redirectUri":"`+redirectURI+`"}`)
	require.Equal(t, http.StatusCreated, code, "公开发起授权应免鉴权成功，响应体：%s", raw)
	assert.True(t, oidcHTTPStateExists(t, oidcHTTPStateFromFake(t, fake)), "发起授权应落状态供回调消费")

	// 回调（公开）：接口本身无 JWT 守卫——无效 state 折业务码 11032（400）而非 401
	code, raw = oidcHTTPDo(t, srv, http.MethodPost, "/admin/account/oidc/callback", "",
		`{"code":"auth-code","state":"no-such-state"}`)
	require.Equal(t, http.StatusBadRequest, code, "无效 state 应折 11032（400），响应体：%s", raw)
	assert.Contains(t, string(raw), "11032")

	// SECTION: 直连探针：浏览器直连（Accept 不可约束的协议端点）钉住回调豁免登记

	// 回调经豁免放行抵达 handler（无效 state 折业务码 11032）；对照：同 Accept
	// 打公开摘要被内容协商件拦下（裸 400、无业务码）——证明回调可达是豁免
	// 生效而非协商件漏拦
	direct := func(method, path, body string) (int, []byte) {
		t.Helper()
		var payload io.Reader
		if body != "" {
			payload = strings.NewReader(body)
		}
		req, err := http.NewRequest(method, srv.URL+path, payload)
		require.NoError(t, err)
		req.Header.Set("Accept", "text/html")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		raw, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		return resp.StatusCode, raw
	}
	code, raw = direct(http.MethodPost, "/admin/account/oidc/callback", `{"code":"x","state":"no-such-state"}`)
	require.Equal(t, http.StatusBadRequest, code, "浏览器直连回调应经豁免抵达 handler（无效 state 折 400），响应体：%s", raw)
	assert.Contains(t, string(raw), "11032", "直连回调应折业务码 11032（豁免生效到 handler）")

	code, raw = direct(http.MethodGet, "/admin/account/oidc/providers/public", "")
	require.Equal(t, http.StatusBadRequest, code, "非 JSON 族 Accept 的公开摘要应被内容协商件拦下")
	assert.NotContains(t, string(raw), "11032", "协商件裸 400 不得携带业务码（对照证明豁免放行而非漏拦）")

	// SECTION: 受保护组 12 条：无 Bearer 一律 401（AdminGuard 在守卫）

	guardProbes := []struct {
		method, path, body string
	}{
		{http.MethodGet, "/admin/account/oidc/providers", ""},
		{http.MethodGet, "/admin/account/oidc/providers/" + pid, ""},
		{http.MethodPost, "/admin/account/oidc/providers", `{}`},
		{http.MethodPut, "/admin/account/oidc/providers/" + pid, `{}`},
		{http.MethodDelete, "/admin/account/oidc/providers/" + pid, ""},
		{http.MethodPost, "/admin/account/oidc/providers/" + pid + "/test", `{}`},
		{http.MethodGet, "/admin/account/oidc/providers/" + pid + "/bindings", ""},
		{http.MethodGet, "/admin/account/oidc/bindings/me", ""},
		{http.MethodPost, "/admin/account/oidc/bindings/authorize", `{}`},
		{http.MethodDelete, "/admin/account/oidc/bindings/me/1", ""},
		{http.MethodGet, "/admin/account/users/" + pid + "/oidc-bindings", ""},
		{http.MethodDelete, "/admin/account/oidc/bindings/1", ""},
	}
	for _, p := range guardProbes {
		code, raw = oidcHTTPDo(t, srv, p.method, p.path, "", p.body)
		assert.Equal(t, http.StatusUnauthorized, code, "无 Bearer 的 %s %s 应被 AdminGuard 拒绝，响应体：%s", p.method, p.path, raw)
	}

	// SECTION: 正向段：合法 Bearer 创建身份源 + 详情读回

	// 凭证加密密钥（clientSecret 加密落库的前置；进程级状态，用例结束复位）
	require.NoError(t, secrets.Init(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))))
	t.Cleanup(secrets.ResetForTest)

	adminAccount := "oidc-http-guard-admin@t.com"
	createGuardFlowUser(t, adminAccount, "guard-pass-123", "守卫用例管理员", int8(RoleSuper))
	token := adminFlowLogin(t, srv, adminAccount, "guard-pass-123")

	issuer := "https://idp.example.test/realms/main"
	body := `{"name":"oidc-http-guard-api","displayName":"守卫显示名","issuerUrl":"` + issuer +
		`","clientId":"client-guard","clientSecret":"sec-ret"}`
	code, raw = oidcHTTPDo(t, srv, http.MethodPost, "/admin/account/oidc/providers", token, body)
	require.Equal(t, http.StatusCreated, code, "创建身份源应成功，响应体：%s", raw)

	var created struct {
		ID              uint   `json:"id"`
		IssuerURL       string `json:"issuerUrl"`
		HasClientSecret bool   `json:"hasClientSecret"`
	}
	require.NoError(t, json.Unmarshal(raw, &created))
	require.NotZero(t, created.ID)
	t.Cleanup(func() {
		db, err := global.Database().Get("platform")
		require.NoError(t, err)
		db.Unscoped().Where("id = ?", created.ID).Delete(&model.OIDCProvider{})
	})
	assert.Equal(t, issuer, created.IssuerURL, "issuerUrl 应原样返回")
	assert.True(t, created.HasClientSecret, "密钥应已加密落库（只出布尔）")

	// 详情读回一致
	code, raw = oidcHTTPDo(t, srv, http.MethodGet, "/admin/account/oidc/providers/"+fmt.Sprintf("%d", created.ID), token, "")
	require.Equal(t, http.StatusOK, code, "详情应可达，响应体：%s", raw)
	var detail struct {
		IssuerURL string `json:"issuerUrl"`
	}
	require.NoError(t, json.Unmarshal(raw, &detail))
	assert.Equal(t, issuer, detail.IssuerURL, "详情读回的 issuerUrl 应原样")
}

// TestOIDCHTTPBind401RetryAnd403CSRF 绑定回调的安全序：过期 Bearer → 401 且
// 不消耗 state（新 Bearer 重试同一 (code, state) 成功）；他人 Bearer →
// 403 11035 且 state 作废（绝不 401，避免触发无辜用户的令牌刷新或强退）。
func TestOIDCHTTPBind401RetryAnd403CSRF(t *testing.T) {
	srv := oidcFlowServer(t)

	ownerAccount, otherAccount := "oidc-http-owner@t.com", "oidc-http-other@t.com"
	createGuardFlowUser(t, ownerAccount, "bind-pass-123", "绑定发起者", int8(RoleSuper))
	createGuardFlowUser(t, otherAccount, "other-pass-123", "无关用户", int8(RoleSuper))
	owner, other := oidcHTTPUser(t, ownerAccount), oidcHTTPUser(t, otherAccount)
	provider := oidcHTTPCreateProvider(t, "oidc-http-bind", nil)
	provider2 := oidcHTTPCreateProvider(t, "oidc-http-bind-2", nil)

	// 协议客户端换测试替身：换票恒返回同一预设外部身份（用例结束还原工厂）
	fake := &oidc.FakeClient{
		AuthorizeURL: "https://idp.example.test/authorize?x=1",
		IdentityVal: &oidc.Identity{
			Subject:           "sub-http-bind-1",
			PreferredUsername: "http-bind-user",
			Email:             "http-bind@example.test",
			EmailVerified:     true,
		},
	}
	oidcHTTPInjectFakeClient(t, fake)

	// 回调流程会落绑定行（sub-http-bind-1）——用例结束清理，防毒同包
	// 后续按身份源分页的用例（provider_id 自增复用同一编号时撞数）
	bindDB, err := global.Database().Get("platform")
	require.NoError(t, err)
	t.Cleanup(func() {
		bindDB.Unscoped().
			Where("subject = ?", "sub-http-bind-1").
			Delete(&model.OIDCAccountBind{})
	})

	tokenOwner := adminFlowLogin(t, srv, ownerAccount, "bind-pass-123")
	tokenOther := adminFlowLogin(t, srv, otherAccount, "other-pass-123")
	redirectURI := srv.URL + "/auth/oidc/callback"
	callback := "/admin/account/oidc/callback"

	// 发起绑定授权（自助路由 + 本人 Bearer）
	code, raw := oidcHTTPDo(t, srv, http.MethodPost, "/admin/account/oidc/bindings/authorize", tokenOwner,
		`{"providerId":`+fmt.Sprintf("%d", provider.ID)+`,"redirectUri":"`+redirectURI+`"}`)
	require.Equal(t, http.StatusCreated, code, "发起绑定授权应成功，响应体：%s", raw)
	state := oidcHTTPStateFromFake(t, fake)

	// 过期 Bearer → 401 且 state 不消耗
	code, raw = oidcHTTPDo(t, srv, http.MethodPost, callback, oidcHTTPExpiredToken(t, owner),
		`{"code":"auth-code-1","state":"`+state+`"}`)
	require.Equal(t, http.StatusUnauthorized, code, "过期 Bearer 的绑定回调应 401，响应体：%s", raw)
	assert.True(t, oidcHTTPStateExists(t, state), "401 不得消耗 state（前端刷新重试的依据）")
	assert.Len(t, fake.ExchangeCalls, 0, "鉴权失败发生在换票之前，不得发起协议换票")

	// 新 Bearer 重试同一 (code, state) → 绑定成功
	code, raw = oidcHTTPDo(t, srv, http.MethodPost, callback, tokenOwner,
		`{"code":"auth-code-1","state":"`+state+`"}`)
	require.Equal(t, http.StatusCreated, code, "刷新后重试同一 (code,state) 应绑定成功，响应体：%s", raw)
	var cb struct {
		Mode    string `json:"mode"`
		Binding *struct {
			ID         uint   `json:"id"`
			ProviderID uint   `json:"providerId"`
			UserID     uint   `json:"userId"`
			Subject    string `json:"subject"`
		} `json:"binding"`
	}
	require.NoError(t, json.Unmarshal(raw, &cb))
	assert.Equal(t, "bind", cb.Mode, "绑定回调应返回 bind 模式")
	require.NotNil(t, cb.Binding, "bind 模式应返回绑定记录")
	assert.Equal(t, provider.ID, cb.Binding.ProviderID)
	assert.Equal(t, owner.ID, cb.Binding.UserID)
	assert.Equal(t, fake.IdentityVal.Subject, cb.Binding.Subject)
	assert.False(t, oidcHTTPStateExists(t, state), "绑定成功的 state 应已原子消费")
	assert.Equal(t, int64(1), oidcHTTPBindCount(t, provider.ID, owner.ID))
	assert.Len(t, fake.ExchangeCalls, 1, "401 一轮+成功一轮只发生一次真实换票")

	// SECTION: CSRF：他人 Bearer 调同一回调 → 403 11035 且 state 作废

	// 发起者刚绑定第一身份源，改用第二身份源再发起
	code, raw = oidcHTTPDo(t, srv, http.MethodPost, "/admin/account/oidc/bindings/authorize", tokenOwner,
		`{"providerId":`+fmt.Sprintf("%d", provider2.ID)+`,"redirectUri":"`+redirectURI+`"}`)
	require.Equal(t, http.StatusCreated, code, "第二次发起绑定授权应成功，响应体：%s", raw)
	state2 := oidcHTTPStateFromFake(t, fake)

	code, raw = oidcHTTPDo(t, srv, http.MethodPost, callback, tokenOther,
		`{"code":"auth-code-2","state":"`+state2+`"}`)
	require.Equal(t, http.StatusForbidden, code, "他人 Bearer 的绑定回调应 403（绝不 401 防无辜强退），响应体：%s", raw)
	assert.Contains(t, string(raw), "11035")
	assert.False(t, oidcHTTPStateExists(t, state2), "归属不符应作废 state")
	assert.Equal(t, int64(0), oidcHTTPBindCount(t, provider2.ID, other.ID), "CSRF 拒绝不得落绑定")
	assert.Len(t, fake.ExchangeCalls, 1, "403 分支在换票之前拒绝，不得发起协议换票")
}

// TestOIDCHTTPProviderBindingsPathParam 绑定分页的路径参数即身份源（面与
// service 层的接缝）：controller 必读 :id 填 ProviderID——query 不带
// providerId 正常分页；query 带冲突 providerId 以路径值为准（query 传值不得
// 跨身份源越权查询）。
func TestOIDCHTTPProviderBindingsPathParam(t *testing.T) {
	srv := oidcFlowServer(t)
	db, err := global.Database().Get("platform")
	require.NoError(t, err)

	adminAccount := "oidc-http-bindpage-admin@t.com"
	createGuardFlowUser(t, adminAccount, "bindpage-pass-123", "绑定页管理员", int8(RoleSuper))
	token := adminFlowLogin(t, srv, adminAccount, "bindpage-pass-123")

	pa := oidcHTTPCreateProvider(t, "oidc-http-bindpage-a", nil)
	pb := oidcHTTPCreateProvider(t, "oidc-http-bindpage-b", nil)

	userAccount := "oidc-http-bindpage-u@t.com"
	createGuardFlowUser(t, userAccount, "bind-u-pass-123", "绑定用户", int8(RoleUser))
	user := oidcHTTPUser(t, userAccount)

	bindA := &model.OIDCAccountBind{ProviderID: pa.ID, UserID: user.ID, Subject: "sub-bindpage-a", Username: "u-a", BindAt: time.Now()}
	bindB := &model.OIDCAccountBind{ProviderID: pb.ID, UserID: user.ID, Subject: "sub-bindpage-b", Username: "u-b", BindAt: time.Now()}
	require.NoError(t, db.Create(bindA).Error)
	require.NoError(t, db.Create(bindB).Error)
	t.Cleanup(func() {
		db.Unscoped().Where("id IN ?", []uint{bindA.ID, bindB.ID}).Delete(&model.OIDCAccountBind{})
	})

	pathA := "/admin/account/oidc/providers/" + fmt.Sprintf("%d", pa.ID) + "/bindings"
	fetch := func(query string) []struct {
		ProviderID uint   `json:"providerId"`
		Subject    string `json:"subject"`
	} {
		t.Helper()
		code, raw := oidcHTTPDo(t, srv, http.MethodGet, pathA+query, token, "")
		require.Equal(t, http.StatusOK, code, "路径传参分页应成功，响应体：%s", raw)
		var page []struct {
			ProviderID uint   `json:"providerId"`
			Subject    string `json:"subject"`
		}
		require.NoError(t, json.Unmarshal(raw, &page))
		return page
	}

	// 路径传参正常分页（不带 query providerId）
	items := fetch("")
	require.Len(t, items, 1, "身份源 A 下应恰一条绑定")
	assert.Equal(t, pa.ID, items[0].ProviderID)
	assert.Equal(t, bindA.Subject, items[0].Subject)

	// query 带冲突 providerId：以路径值为准，不采纳 query
	items = fetch("?providerId=" + fmt.Sprintf("%d", pb.ID))
	require.Len(t, items, 1, "query 冲突时仍按路径身份源分页")
	assert.Equal(t, pa.ID, items[0].ProviderID, "query 传值不得越过路径参数（防跨身份源越权查询）")
	assert.Equal(t, bindA.Subject, items[0].Subject)
}

// oidcHTTPAuditCapture 记录式假生产者：截获领域审计事件（形态照 service 包
// captureProducer——HTTP 侧另起一份，两包测试不可互引私有件）。
type oidcHTTPAuditCapture struct{ events []audit.Event }

func (p *oidcHTTPAuditCapture) Start(context.Context) error    { return nil }
func (p *oidcHTTPAuditCapture) Shutdown(context.Context) error { return nil }
func (p *oidcHTTPAuditCapture) Produce(_ context.Context, _ string, message []byte, _ ...mq.ProduceOption) error {
	var ev audit.Event
	if err := json.Unmarshal(message, &ev); err != nil {
		return err
	}
	p.events = append(p.events, ev)
	return nil
}

func (p *oidcHTTPAuditCapture) ProduceBatch(context.Context, string, [][]byte, ...mq.ProduceOption) error {
	return nil
}

// oidcHTTPCaptureAudit 打开领域审计并截获事件（用例结束还原配置、反注册生产者）。
func oidcHTTPCaptureAudit(t *testing.T) *oidcHTTPAuditCapture {
	t.Helper()

	const engine = "test-account-oidc-http-audit"
	producer := &oidcHTTPAuditCapture{}
	mqhelper.RegisterProducer(engine, func() (mq.IProducer, error) { return producer, nil })
	t.Cleanup(func() { mqhelper.UnregisterProducerForTest(engine) })

	cfg := global.Config()
	savedEngine, savedEnabled := cfg.Producer.Engine, cfg.Server.Admin.Audit.Enabled
	cfg.Producer.Engine, cfg.Server.Admin.Audit.Enabled = engine, true
	t.Cleanup(func() { cfg.Producer.Engine, cfg.Server.Admin.Audit.Enabled = savedEngine, savedEnabled })
	return producer
}

// TestOIDCHTTPBindCallbackAuditActor 绑定回调的领域审计操作者贯通：公开回调
// 无 guard 链，控制器须在消费 state 前预解析 Bearer 并以 Actor 注入请求 ctx
// ——事件 ActorID/Account 非零且等于发起绑定的登录用户（传 *gin.Context 会
// 因 ContextWithFallback=false 丢失 Actor 与 trace）。
func TestOIDCHTTPBindCallbackAuditActor(t *testing.T) {
	srv := oidcFlowServer(t)

	account := "oidc-http-audit@t.com"
	createGuardFlowUser(t, account, "audit-pass-123", "审计用户", int8(RoleSuper))
	user := oidcHTTPUser(t, account)
	provider := oidcHTTPCreateProvider(t, "oidc-http-audit", nil)

	fake := &oidc.FakeClient{
		AuthorizeURL: "https://idp.example.test/authorize?x=1",
		IdentityVal: &oidc.Identity{
			Subject:           "sub-http-audit",
			PreferredUsername: "audit-user",
			Email:             "audit@example.test",
			EmailVerified:     true,
		},
	}
	oidcHTTPInjectFakeClient(t, fake)

	// 回调流程会落绑定行（sub-http-audit）——用例结束清理，防毒同包
	// 后续按身份源分页的用例（形态同 TestOIDCHTTPBind401RetryAnd403CSRF：
	// MySQL 5.6 系自增计数随表重建回落 max+1，残留行会与下轮复用的小 id 撞键）
	bindDB, err := global.Database().Get("platform")
	require.NoError(t, err)
	t.Cleanup(func() {
		bindDB.Unscoped().
			Where("subject = ?", "sub-http-audit").
			Delete(&model.OIDCAccountBind{})
	})

	token := adminFlowLogin(t, srv, account, "audit-pass-123")
	producer := oidcHTTPCaptureAudit(t)

	// 真实 HTTP 全链：发起绑定授权 → 绑定回调
	redirectURI := srv.URL + "/auth/oidc/callback"
	code, raw := oidcHTTPDo(t, srv, http.MethodPost, "/admin/account/oidc/bindings/authorize", token,
		`{"providerId":`+fmt.Sprintf("%d", provider.ID)+`,"redirectUri":"`+redirectURI+`"}`)
	require.Equal(t, http.StatusCreated, code, "发起绑定授权应成功，响应体：%s", raw)
	state := oidcHTTPStateFromFake(t, fake)

	code, raw = oidcHTTPDo(t, srv, http.MethodPost, "/admin/account/oidc/callback", token,
		`{"code":"auth-code","state":"`+state+`"}`)
	require.Equal(t, http.StatusCreated, code, "绑定回调应成功，响应体：%s", raw)

	// 领域审计事件：操作者取自注入的 Actor（非 gin context 直传的零值）
	var found *audit.Event
	for i := range producer.events {
		if producer.events[i].ActionType == "oidc_bind.create" {
			found = &producer.events[i]
		}
	}
	require.NotNil(t, found, "绑定回调应产出领域审计事件，实际: %+v", producer.events)
	assert.NotZero(t, found.ActorID, "操作者不得为零（控制器直传 *gin.Context 会丢失 Actor）")
	assert.Equal(t, user.ID, found.ActorID, "ActorID 应等于发起绑定的登录用户")
	assert.Equal(t, account, found.Account, "Account 应等于发起绑定的登录账号")
}
