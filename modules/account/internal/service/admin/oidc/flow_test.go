package oidc

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/alicebob/miniredis/v2"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/dao"
	moecode "server-api/modules/account/internal/ecode"
	"server-api/modules/account/internal/model"
	oidc "server-api/modules/account/internal/oidc"
	"server-api/shared/ecode"
)

// SECTION: 流程测试辅助（状态机/回调/账号生成专用）

// activeMiniRedis 当前用例的 miniredis 实例（withMiniRedis 登记，用例结束置空；
// 测试串行执行，供深层断言直查键与 TTL）。
var activeMiniRedis *miniredis.Miniredis

// mustMiniRedis 取当前用例的 miniredis（未起直接失败）。
func mustMiniRedis(t *testing.T) *miniredis.Miniredis {
	t.Helper()
	require.NotNil(t, activeMiniRedis, "用例未调用 withMiniRedis")
	return activeMiniRedis
}

// withMiniRedis 起一个 miniredis 并换入本流程的两条 Redis 依赖：
//   - state 存取缝（stateRedisClient，默认 global.Redis().Get(default 连接)
//     ——包外无注入缝，ClientFactory 同族函数缝先例）；状态键走 DB 0；
//   - 管理端会话连接（session:admin，Register 顶替在先注册，先例
//     account/helper 的 session_store_test.go）——IssueForUser 签发 refresh
//     需要它，DB 11。
//
// 两个独立 go-redis 客户端（各自连接池内 SELECT，互不串库）；用例结束全部
// 还原（-count=2 幂等）。本包用例共享包级缝，均不得 t.Parallel。
func withMiniRedis(t *testing.T) *miniredis.Miniredis {
	t.Helper()
	mr := miniredis.RunT(t)

	stateClient := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	sessionClient := goredis.NewClient(&goredis.Options{Addr: mr.Addr(), DB: 11})
	t.Cleanup(func() {
		_ = stateClient.Close()
		_ = sessionClient.Close()
	})

	savedState := stateRedisClient
	stateRedisClient = func() (*goredis.Client, error) { return stateClient, nil }
	t.Cleanup(func() { stateRedisClient = savedState })

	prevAdmin, prevErr := global.Redis().Get(global.RedisSessionAdmin)
	require.NoError(t, global.Redis().Register(global.RedisSessionAdmin, sessionClient))
	t.Cleanup(func() {
		if prevErr == nil {
			_ = global.Redis().Register(global.RedisSessionAdmin, prevAdmin)
			return
		}
		_ = global.Redis().Unregister(global.RedisSessionAdmin)
	})

	activeMiniRedis = mr
	t.Cleanup(func() { activeMiniRedis = nil })

	return mr
}

// withRedisDown 换入「Redis 不可用」缝：状态存取须折 11011，绝不降级。
func withRedisDown(t *testing.T) {
	t.Helper()
	saved := stateRedisClient
	stateRedisClient = func() (*goredis.Client, error) {
		return nil, errors.New("redis client is disabled")
	}
	t.Cleanup(func() { stateRedisClient = saved })
}

// stateKeyExists 直查 miniredis 上的 state 键（断言「不消耗 state」用）。
func stateKeyExists(t *testing.T, mr *miniredis.Miniredis, state string) bool {
	t.Helper()
	return mr.Exists(stateKeyPrefix + state)
}

// injectLoginGate 注入管理端登录资格闸替身（用例结束复位注册态）。
func injectLoginGate(t *testing.T, fn func(ctx context.Context, userID uint) bool) {
	t.Helper()
	registry.RegisterAdminLoginGate(fn)
	t.Cleanup(registry.ResetForTest)
}

// roleHookRecorder 记录式角色钩子替身：BindRole 调用留痕，IsSuper 可编排。
type roleHookRecorder struct {
	mu        sync.Mutex
	bindCalls []bindCall
}

// bindCall BindRole 的一次调用记录。
type bindCall struct {
	UserID uint
	RoleID uint
}

func (r *roleHookRecorder) record(userID, roleID uint) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.bindCalls = append(r.bindCalls, bindCall{userID, roleID})
}

func (r *roleHookRecorder) calls() []bindCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]bindCall(nil), r.bindCalls...)
}

// injectFlowRoleHook 注入可编排的角色钩子（check/IsSuper 逐用例定制，
// BindRole 记录供断言；用例结束复位注册态）。
func injectFlowRoleHook(
	t *testing.T,
	check func(ctx context.Context, roleID uint) (bool, error),
	isSuper func(ctx context.Context, userID uint) (bool, error),
) *roleHookRecorder {
	t.Helper()
	return injectFlowRoleHookWithFallback(t, check, isSuper, nil)
}

// injectFlowRoleHookWithFallback injectFlowRoleHook 的四函数形态：追加
// FallbackDefaultRoleID 兜底回调注入（nil=不注入，取回即出厂缺省 nil；
// 用例结束复位注册态）。
func injectFlowRoleHookWithFallback(
	t *testing.T,
	check func(ctx context.Context, roleID uint) (bool, error),
	isSuper func(ctx context.Context, userID uint) (bool, error),
	fallback func(ctx context.Context) (uint, error),
) *roleHookRecorder {
	t.Helper()
	rec := &roleHookRecorder{}
	registry.RegisterAdminRoleHook(registry.AdminRoleHook{
		CheckDefaultRole: check,
		BindRole: func(ctx context.Context, userID, roleID uint) error {
			rec.record(userID, roleID)
			return nil
		},
		IsSuper:               isSuper,
		FallbackDefaultRoleID: fallback,
	})
	t.Cleanup(registry.ResetForTest)
	return rec
}

// withCORSOrigins 注入管理端 CORS 白名单（内存配置，用例结束还原）。
func withCORSOrigins(t *testing.T, origins []string) {
	t.Helper()
	cfg := global.Config()
	saved := cfg.Server.Admin.CORS.Origins
	cfg.Server.Admin.CORS.Origins = origins
	t.Cleanup(func() { cfg.Server.Admin.CORS.Origins = saved })
}

// identityFixture 造一份回调身份（IdP claims 快照）。
func identityFixture(sub, username, email string, verified bool) *oidc.Identity {
	return &oidc.Identity{
		Subject:           sub,
		PreferredUsername: username,
		Email:             email,
		EmailVerified:     verified,
		Name:              username + "-name",
	}
}

// cleanupFlowArtifacts 清理自动建号/自动绑定用例产生的行（users/user_stats/
// user_roles/user_login_logs/oidc_account_binds，含软删；用例前预清一次 +
// 用例结束清一次，-count=2 与跨用例互不污染）。显式 ID 覆盖场景（id==1）
// 由 createFlowUser 自理。
func cleanupFlowArtifacts(t *testing.T, accounts, subjects []string) {
	t.Helper()
	db := oidcTestDB(t)
	clean := func() {
		var ids []uint
		db.Unscoped().Model(&model.User{}).Where("account IN ?", accounts).Pluck("id", &ids)
		if len(ids) > 0 {
			db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserStat{})
			db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserRole{})
			db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserLoginLog{})
			db.Unscoped().Where("id IN ?", ids).Delete(&model.User{})
		}
		if len(subjects) > 0 {
			db.Unscoped().Where("subject IN ?", subjects).Delete(&model.OIDCAccountBind{})
		}
	}
	clean()
	t.Cleanup(clean)
}

// createFlowUser 直建带角色行的本地用户（users + user_roles；auto_bind/
// 自愈用例的既有账号夹具）。id>0 时显式指定 ID（防超管接管 id==1 分支用）。
func createFlowUser(t *testing.T, account string, state int8, genre attr.Role, id uint) *model.User {
	t.Helper()
	db := oidcTestDB(t)
	if id > 0 {
		// 显式 ID 前先清掉可能占位的行（含软删）
		db.Unscoped().Where("id = ?", id).Delete(&model.User{})
	}
	cleanupFlowArtifacts(t, []string{account}, nil)

	user := &model.User{
		ID:           id,
		Account:      account,
		Nickname:     account + "-nick",
		State:        state,
		CheckedGenre: uint8(genre),
	}
	require.NoError(t, db.Create(user).Error)
	role := &model.UserRole{Genre: uint8(genre), UserID: user.ID}
	require.NoError(t, db.Create(role).Error)
	return user
}

// flowClient 取当前注入的 FakeClient（injectClient 后调用）。
func flowClient(t *testing.T) *oidc.FakeClient {
	t.Helper()
	client := ClientFactory()
	fake, ok := client.(*oidc.FakeClient)
	require.True(t, ok, "测试期协议客户端应为 FakeClient，实际 %T", client)
	return fake
}

// redirectOrigin/redirectHost 从回调地址拆 origin 与 host（测试入参构造用，
// 与服务层 redirOrigin 口径一致：scheme://host[:port]）。
func redirectOrigin(raw string) string {
	i := strings.Index(raw, "://")
	if i < 0 {
		return ""
	}
	rest := raw[i+3:]
	if j := strings.IndexAny(rest, "/?#"); j >= 0 {
		rest = rest[:j]
	}
	return raw[:i+3] + rest
}

func redirectHost(raw string) string {
	origin := redirectOrigin(raw)
	i := strings.Index(origin, "://")
	if i < 0 {
		return ""
	}
	return origin[i+3:]
}

// authorizeLoginForTest 走真实 AuthorizeLogin 拿授权响应与 state。
func authorizeLoginForTest(t *testing.T, ctx context.Context, providerID uint, redirectURI string) (*AuthorizeResponse, string) {
	t.Helper()
	resp, err := new(Service).AuthorizeLogin(ctx, providerID,
		&AuthorizeLoginRequest{RedirectURI: redirectURI}, redirectOrigin(redirectURI), redirectHost(redirectURI))
	require.NoError(t, err)
	require.Len(t, flowClient(t).AuthorizeCalls, 1)
	return resp, flowClient(t).AuthorizeCalls[0].State
}

// loginCallback 登录回调（无 bindUserResolver——login purpose 不鉴权）。
func loginCallback(ctx context.Context, in *CallbackRequest) (*CallbackResponse, error) {
	return new(Service).HandleCallback(ctx, in, nil)
}

// bindCallback 绑定回调（resolver 固定归属=bindUserID）。
func bindCallback(ctx context.Context, in *CallbackRequest, bindUserID uint) (*CallbackResponse, error) {
	return new(Service).HandleCallback(ctx, in, func() (uint, error) { return bindUserID, nil })
}

// 回调地址夹具：固定（身份源配置 redirect_uri 优先）与动态（同 Origin/Host）。
const (
	fixedCallbackURI   = "https://fixed.example.com/auth/oidc/callback"
	defaultCallbackURI = "http://127.0.0.1:8088/auth/oidc/callback"
)

// accountPattern 自动生成账号的合法字符集（清洗后恒形）。
var accountPattern = regexp.MustCompile(`^[a-z0-9._-]+$`)

// SECTION: 1. redirect_uri 校验（防开放重定向/code 劫持）

func TestRedirectURIValidation(t *testing.T) {
	ctx := context.Background()
	const (
		fixedURI = "https://fixed.example.com/auth/oidc/callback"
		localURI = "http://127.0.0.1:8088/auth/oidc/callback"
	)
	svc := new(Service)

	newProvider := func(t *testing.T, name string, mutate func(*CreateProviderRequest)) *ProviderEntity {
		t.Helper()
		cleanupProvider(t, name)
		return createProviderForTest(t, ctx, name, func(in *CreateProviderRequest) {
			in.Enabled = true
			if mutate != nil {
				mutate(in)
			}
		})
	}

	authorize := func(providerID uint, redirectURI, reqOrigin, reqHost string) error {
		fake := &oidc.FakeClient{AuthorizeURL: "https://idp.example.test/authorize?x=1"}
		injectClient(t, fake)
		_, err := svc.AuthorizeLogin(ctx, providerID, &AuthorizeLoginRequest{RedirectURI: redirectURI}, reqOrigin, reqHost)
		return err
	}

	t.Run("固定redirect_uri全等通过且写入状态", func(t *testing.T) {
		mr := withMiniRedis(t)
		fake := &oidc.FakeClient{AuthorizeURL: "https://idp.example.test/authorize?x=1"}
		injectClient(t, fake)
		p := newProvider(t, "flow-redir-fixed", func(in *CreateProviderRequest) { in.RedirectURI = fixedURI })

		resp, err := svc.AuthorizeLogin(ctx, p.ID, &AuthorizeLoginRequest{RedirectURI: fixedURI},
			redirectOrigin(fixedURI), redirectHost(fixedURI))
		require.NoError(t, err)
		assert.NotEmpty(t, resp.AuthorizeURL)

		require.Len(t, fake.AuthorizeCalls, 1)
		call := fake.AuthorizeCalls[0]
		assert.Equal(t, fixedURI, call.RedirectURI, "固定 redirect_uri 原样带出")
		assert.NotEmpty(t, call.State)
		assert.NotEmpty(t, call.Nonce)
		assert.NotEmpty(t, call.CodeChallenge)

		// 状态载荷与 TTL（键前缀 oidc:state:，TTL ≤ 5 分钟）
		key := stateKeyPrefix + call.State
		assert.True(t, mr.Exists(key), "发起授权应写入状态键")
		payload, err := GetState(ctx, call.State)
		require.NoError(t, err)
		require.NotNil(t, payload)
		assert.Equal(t, purposeLogin, payload.Purpose)
		assert.Equal(t, p.ID, payload.ProviderID)
		assert.Equal(t, fixedURI, payload.RedirectURI)
		assert.Zero(t, payload.BindUserID)
		assert.Equal(t, payload.Nonce, call.Nonce)
		ttl := mr.TTL(key)
		assert.Greater(t, ttl, time.Duration(0), "状态键应有 TTL")
		assert.LessOrEqual(t, ttl, stateTTL, "TTL 不应超过 5 分钟")
	})

	t.Run("固定redirect_uri前端传值不一致拒400", func(t *testing.T) {
		withMiniRedis(t)
		p := newProvider(t, "flow-redir-mismatch", func(in *CreateProviderRequest) { in.RedirectURI = fixedURI })

		err := authorize(p.ID, localURI, redirectOrigin(localURI), redirectHost(localURI))
		require.Error(t, err)
		assert.True(t, xerror.IsXCode(err, ecode.ErrorBadRequest), "实际: %v", err)
	})

	t.Run("动态同Origin同Host的http回调通过", func(t *testing.T) {
		withMiniRedis(t)
		p := newProvider(t, "flow-redir-dyn-http", nil)

		require.NoError(t, authorize(p.ID, localURI, redirectOrigin(localURI), redirectHost(localURI)),
			"同 Origin + 同 Host（http）应放行")
	})

	t.Run("动态https命中CORS白名单通过", func(t *testing.T) {
		withMiniRedis(t)
		withCORSOrigins(t, []string{"https://admin.example.com"})
		p := newProvider(t, "flow-redir-dyn-cors", nil)

		uri := "https://admin.example.com/auth/oidc/callback"
		// reqHost 与回调主机不同：仅 CORS 白名单命中放行（反代终结 HTTPS 场景的补集）
		require.NoError(t, authorize(p.ID, uri, redirectOrigin(uri), "api.internal.local"))
	})

	t.Run("非callback路径拒400", func(t *testing.T) {
		withMiniRedis(t)
		p := newProvider(t, "flow-redir-path", nil)

		err := authorize(p.ID, "http://127.0.0.1:8088/auth/oidc/other", "http://127.0.0.1:8088", "127.0.0.1:8088")
		assert.True(t, xerror.IsXCode(err, ecode.ErrorBadRequest), "实际: %v", err)
	})

	t.Run("带query拒400", func(t *testing.T) {
		withMiniRedis(t)
		p := newProvider(t, "flow-redir-query", nil)

		err := authorize(p.ID, "http://127.0.0.1:8088/auth/oidc/callback?x=1", "http://127.0.0.1:8088", "127.0.0.1:8088")
		assert.True(t, xerror.IsXCode(err, ecode.ErrorBadRequest), "实际: %v", err)
	})

	t.Run("带fragment拒400", func(t *testing.T) {
		withMiniRedis(t)
		p := newProvider(t, "flow-redir-frag", nil)

		err := authorize(p.ID, "http://127.0.0.1:8088/auth/oidc/callback#frag", "http://127.0.0.1:8088", "127.0.0.1:8088")
		assert.True(t, xerror.IsXCode(err, ecode.ErrorBadRequest), "实际: %v", err)
	})

	t.Run("带userinfo拒400", func(t *testing.T) {
		withMiniRedis(t)
		p := newProvider(t, "flow-redir-userinfo", nil)

		uri := "https://evil@admin.example.com/auth/oidc/callback"
		err := authorize(p.ID, uri, redirectOrigin(uri), "admin.example.com")
		assert.True(t, xerror.IsXCode(err, ecode.ErrorBadRequest), "实际: %v", err)
	})

	t.Run("跨站Origin拒400", func(t *testing.T) {
		withMiniRedis(t)
		p := newProvider(t, "flow-redir-cross", nil)

		err := authorize(p.ID, localURI, "http://evil.example.com", "127.0.0.1:8088")
		require.Error(t, err, "回调 origin 与请求 Origin 不同站必须拒绝")
		assert.True(t, xerror.IsXCode(err, ecode.ErrorBadRequest), "实际: %v", err)
	})

	t.Run("非白名单且非同host拒400", func(t *testing.T) {
		withMiniRedis(t)
		withCORSOrigins(t, nil)
		p := newProvider(t, "flow-redir-nowhitelist", nil)

		uri := "https://admin.example.com/auth/oidc/callback"
		err := authorize(p.ID, uri, redirectOrigin(uri), "other.example.net")
		assert.True(t, xerror.IsXCode(err, ecode.ErrorBadRequest), "实际: %v", err)
	})

	t.Run("非httphttps_scheme拒400", func(t *testing.T) {
		withMiniRedis(t)
		p := newProvider(t, "flow-redir-ftp", nil)

		err := authorize(p.ID, "ftp://127.0.0.1/auth/oidc/callback", "", "127.0.0.1")
		assert.True(t, xerror.IsXCode(err, ecode.ErrorBadRequest), "实际: %v", err)
	})

	t.Run("身份源不存在拒11021", func(t *testing.T) {
		withMiniRedis(t)
		err := authorize(987654321, localURI, redirectOrigin(localURI), redirectHost(localURI))
		assert.True(t, xerror.IsXCode(err, moecode.OIDCProviderNotFound), "实际: %v", err)
	})

	t.Run("身份源停用拒11022", func(t *testing.T) {
		withMiniRedis(t)
		p := newProvider(t, "flow-redir-disabled", nil)
		// 建后停用
		db := oidcTestDB(t)
		require.NoError(t, db.Model(&model.OIDCProvider{}).Where("id = ?", p.ID).Update("enabled", false).Error)

		err := authorize(p.ID, localURI, redirectOrigin(localURI), redirectHost(localURI))
		assert.True(t, xerror.IsXCode(err, moecode.OIDCProviderDisabled), "实际: %v", err)
	})

	t.Run("动态模式空回调地址拒400", func(t *testing.T) {
		// 请求校验放宽空 redirectUri（固定回调身份源可不传）后，动态模式的
		// 空值必须仍被白名单校验拒 400，不得放行
		withMiniRedis(t)
		p := newProvider(t, "flow-redir-empty", nil)

		err := authorize(p.ID, "", "", "")
		require.Error(t, err, "动态模式空回调地址必须拒绝")
		assert.True(t, xerror.IsXCode(err, ecode.ErrorBadRequest), "实际: %v", err)
	})
}

// SECTION: 2. 登录回调：既有绑定路径

func TestCallbackLoginExistingBind(t *testing.T) {
	ctx := context.Background()
	const (
		providerName = "flow-login-bind"
		secretPlain  = "plain-secret-login"
		account      = "flow_existing_user"
		subject      = "sub-existing"
	)
	cleanupFlowArtifacts(t, []string{account}, []string{subject})

	newProvider := func(t *testing.T, mutate func(*CreateProviderRequest)) *ProviderEntity {
		t.Helper()
		cleanupProvider(t, providerName)
		return createProviderForTest(t, ctx, providerName, func(in *CreateProviderRequest) {
			in.Enabled = true
			if mutate != nil {
				mutate(in)
			}
		})
	}

	t.Run("命中绑定刷新快照并签发会话", func(t *testing.T) {
		withMiniRedis(t)
		withEncryptionKey(t)
		injectLoginGate(t, func(context.Context, uint) bool { return true })
		provider := newProvider(t, func(in *CreateProviderRequest) {
			in.ClientSecret = secretPlain
			in.RedirectURI = fixedCallbackURI
		})
		user := createFlowUser(t, account, 1, attr.RoleUser, 0)
		createTestBind(t, oidcTestDB(t), provider.ID, user.ID, subject)

		identity := identityFixture(subject, "existing-username", "existing@example.com", true)
		fake := &oidc.FakeClient{IdentityVal: identity, AuthorizeURL: "https://idp/auth"}
		injectClient(t, fake)

		_, state := authorizeLoginForTest(t, ctx, provider.ID, fixedCallbackURI)
		// 换票入参契约：状态里的 verifier/nonce 原样透传 + 解密后的明文密钥
		payload, err := GetState(ctx, state)
		require.NoError(t, err)
		require.NotNil(t, payload)

		result, err := loginCallback(ctx, &CallbackRequest{Code: "auth-code", State: state})
		require.NoError(t, err)
		require.NotNil(t, result)
		assert.Equal(t, ModeLogin, result.Mode)
		require.NotNil(t, result.Token)
		assert.NotEmpty(t, result.Token.AccessToken)
		require.NotNil(t, result.Token.Profile)
		assert.Equal(t, user.ID, result.Token.Profile.ID)

		require.Len(t, fake.ExchangeCalls, 1)
		ex := fake.ExchangeCalls[0]
		assert.Equal(t, secretPlain, ex.Cfg.ClientSecret, "换票须用解密后的明文密钥")
		assert.Equal(t, fixedCallbackURI, ex.RedirectURI, "换票 redirect_uri 取状态保存值")
		assert.Equal(t, payload.CodeVerifier, ex.CodeVerifier)
		assert.Equal(t, payload.Nonce, ex.ExpectedNonce)

		// 绑定快照与 last_login_at 已刷新
		bind, err := dao.NewOIDCAccountBind().FirstByProviderSubject(ctx, provider.ID, subject)
		require.NoError(t, err)
		assert.Equal(t, "existing-username", bind.Username)
		assert.Equal(t, "existing@example.com", bind.Email)
		assert.Equal(t, "existing-username-name", bind.Nickname)
		require.NotNil(t, bind.LastLoginAt)
	})

	t.Run("已禁用用户拒11027", func(t *testing.T) {
		withMiniRedis(t)
		provider := newProvider(t, nil)
		user := createFlowUser(t, account, -1, attr.RoleUser, 0)
		createTestBind(t, oidcTestDB(t), provider.ID, user.ID, subject)

		fake := &oidc.FakeClient{IdentityVal: identityFixture(subject, "u", "u@e.test", true)}
		injectClient(t, fake)
		_, state := authorizeLoginForTest(t, ctx, provider.ID, defaultCallbackURI)

		_, err := loginCallback(ctx, &CallbackRequest{Code: "c", State: state})
		assert.True(t, xerror.IsXCode(err, moecode.OIDCUserDisabled), "实际: %v", err)

		// 被拒登录不得推进最近登录时间（「通过后才刷新」）
		bind, ferr := dao.NewOIDCAccountBind().FirstByProviderSubject(ctx, provider.ID, subject)
		require.NoError(t, ferr)
		assert.Nil(t, bind.LastLoginAt, "登录被拒后 last_login_at 应保持空")
	})

	t.Run("无RBAC角色拒11028", func(t *testing.T) {
		withMiniRedis(t)
		// 不注入登录闸：出厂超管判定（genre user 不放行）
		registry.ResetForTest()
		t.Cleanup(registry.ResetForTest)
		provider := newProvider(t, nil)
		user := createFlowUser(t, account, 1, attr.RoleUser, 0)
		createTestBind(t, oidcTestDB(t), provider.ID, user.ID, subject)

		fake := &oidc.FakeClient{IdentityVal: identityFixture(subject, "u", "u@e.test", true)}
		injectClient(t, fake)
		_, state := authorizeLoginForTest(t, ctx, provider.ID, defaultCallbackURI)

		_, err := loginCallback(ctx, &CallbackRequest{Code: "c", State: state})
		assert.True(t, xerror.IsXCode(err, moecode.OIDCNoLoginRole), "实际: %v", err)
	})

	t.Run("state二次提交重放拒11032", func(t *testing.T) {
		withMiniRedis(t)
		injectLoginGate(t, func(context.Context, uint) bool { return true })
		provider := newProvider(t, nil)
		user := createFlowUser(t, account, 1, attr.RoleUser, 0)
		createTestBind(t, oidcTestDB(t), provider.ID, user.ID, subject)

		fake := &oidc.FakeClient{IdentityVal: identityFixture(subject, "u", "u@e.test", true)}
		injectClient(t, fake)
		_, state := authorizeLoginForTest(t, ctx, provider.ID, defaultCallbackURI)

		first, err := loginCallback(ctx, &CallbackRequest{Code: "c1", State: state})
		require.NoError(t, err)
		require.NotNil(t, first.Token)

		_, err = loginCallback(ctx, &CallbackRequest{Code: "c2", State: state})
		assert.True(t, xerror.IsXCode(err, moecode.OIDCStateInvalid), "重放必须拒绝: %v", err)
	})

	t.Run("state过期TTL失效拒11032", func(t *testing.T) {
		mr := withMiniRedis(t)
		provider := newProvider(t, nil)

		fake := &oidc.FakeClient{IdentityVal: identityFixture(subject, "u", "u@e.test", true)}
		injectClient(t, fake)
		_, state := authorizeLoginForTest(t, ctx, provider.ID, defaultCallbackURI)

		// 快进超过状态 TTL：键自然过期（Redis 侧真实过期语义，非直删）
		mr.FastForward(stateTTL + time.Second)

		_, err := loginCallback(ctx, &CallbackRequest{Code: "c", State: state})
		assert.True(t, xerror.IsXCode(err, moecode.OIDCStateInvalid), "过期 state 应折 11032: %v", err)
	})

	t.Run("Redis不可用报11011", func(t *testing.T) {
		withMiniRedis(t)
		withRedisDown(t)
		provider := newProvider(t, nil)

		// 发起：状态写入失败折 11011
		fake := &oidc.FakeClient{AuthorizeURL: "https://idp/auth"}
		injectClient(t, fake)
		_, authErr := new(Service).AuthorizeLogin(ctx, provider.ID,
			&AuthorizeLoginRequest{RedirectURI: defaultCallbackURI}, redirectOrigin(defaultCallbackURI), redirectHost(defaultCallbackURI))
		assert.True(t, xerror.IsXCode(authErr, moecode.SessionRedisDisabled), "发起遇 Redis 不可用应报 11011: %v", authErr)

		// 回调：状态探查失败折 11011
		_, cbErr := loginCallback(ctx, &CallbackRequest{Code: "c", State: "any"})
		assert.True(t, xerror.IsXCode(cbErr, moecode.SessionRedisDisabled), "回调遇 Redis 不可用应报 11011: %v", cbErr)
	})

	t.Run("绑定残留但用户已软删拒11026", func(t *testing.T) {
		withMiniRedis(t)
		provider := newProvider(t, nil)
		user := createFlowUser(t, account, 1, attr.RoleUser, 0)
		createTestBind(t, oidcTestDB(t), provider.ID, user.ID, subject)
		require.NoError(t, oidcTestDB(t).Delete(user).Error, "软删用户（绑定行残留）")

		fake := &oidc.FakeClient{IdentityVal: identityFixture(subject, "u", "u@e.test", true)}
		injectClient(t, fake)
		_, state := authorizeLoginForTest(t, ctx, provider.ID, defaultCallbackURI)

		_, err := loginCallback(ctx, &CallbackRequest{Code: "c", State: state})
		assert.True(t, xerror.IsXCode(err, moecode.OIDCUserNotBound), "绑定账号已失效应按 11026 形态拒绝: %v", err)
	})
}

// SECTION: 3. 登录回调：自动建号路径

// TestCallbackDecryptFailureFallsToSavedData 密文损坏折「数据保存失败」而非
// 11033：decryptProviderSecret 在换票前读密文，解密失败属数据层故障（排障靠
// Warn 日志），不得误导为 IdP 交换失败。
func TestCallbackDecryptFailureFallsToSavedData(t *testing.T) {
	ctx := context.Background()
	const (
		providerName = "flow-decrypt-bad"
		subject      = "sub-decrypt-bad"
	)
	cleanupFlowArtifacts(t, []string{}, []string{subject})

	withMiniRedis(t)
	withEncryptionKey(t)
	injectLoginGate(t, func(context.Context, uint) bool { return true })
	cleanupProvider(t, providerName)
	provider := createProviderForTest(t, ctx, providerName, func(in *CreateProviderRequest) {
		in.Enabled = true
		in.ClientSecret = "plain-secret-bad"
		in.RedirectURI = fixedCallbackURI
	})
	// 创建侧只收明文（服务层加密落库），坏密文须绕过服务层直改库
	require.NoError(t, oidcTestDB(t).Model(&model.OIDCProvider{}).
		Where("id = ?", provider.ID).
		Update("client_secret", "broken-ciphertext").Error)

	fake := &oidc.FakeClient{IdentityVal: identityFixture(subject, "u", "u@e.test", true)}
	injectClient(t, fake)
	_, state := authorizeLoginForTest(t, ctx, provider.ID, fixedCallbackURI)

	_, err := loginCallback(ctx, &CallbackRequest{Code: "auth-code", State: state})
	require.Error(t, err)
	assert.True(t, xerror.IsXCode(err, ecode.ErrorSavedData),
		"解密失败应折数据保存失败，实际：%v", err)
	assert.False(t, xerror.IsXCode(err, moecode.OIDCExchangeFailed), "不得误报 11033")
}

func TestCallbackLoginAutoCreateUser(t *testing.T) {
	ctx := context.Background()
	const (
		providerName = "flow-auto-create"
		account      = "new.user"
		subject      = "sub-create-user"
	)
	cleanupProvider(t, providerName)

	newProvider := func(t *testing.T, mutate func(*CreateProviderRequest)) *ProviderEntity {
		t.Helper()
		cleanupProvider(t, providerName)
		return createProviderForTest(t, ctx, providerName, func(in *CreateProviderRequest) {
			in.Enabled = true
			in.AutoCreateUser = true
			in.DefaultRoleID = 9
			if mutate != nil {
				mutate(in)
			}
		})
	}
	readyFixture := func(t *testing.T) *roleHookRecorder {
		t.Helper()
		withMiniRedis(t)
		rec := injectFlowRoleHook(t,
			func(_ context.Context, roleID uint) (bool, error) { return roleID == 9, nil },
			func(context.Context, uint) (bool, error) { return false, nil })
		injectLoginGate(t, func(context.Context, uint) bool { return true })
		return rec
	}

	t.Run("正常首次登录建号并授予默认角色", func(t *testing.T) {
		hook := readyFixture(t)
		cleanupFlowArtifacts(t, []string{account}, []string{subject})
		producer := captureAudit(t)
		provider := newProvider(t, nil)

		identity := identityFixture(subject, account, "new.user@example.com", true)
		identity.Name = "新用户 昵称"
		identity.Picture = "https://pic.example.com/a.png"
		fake := &oidc.FakeClient{IdentityVal: identity, AuthorizeURL: "https://idp/auth"}
		injectClient(t, fake)
		_, state := authorizeLoginForTest(t, ctx, provider.ID, defaultCallbackURI)

		result, err := loginCallback(ctx, &CallbackRequest{Code: "c", State: state})
		require.NoError(t, err)
		assert.Equal(t, ModeLogin, result.Mode)
		require.NotNil(t, result.Token)
		newUserID := result.Token.Profile.ID
		assert.NotZero(t, newUserID)

		// users 行：空密码、State=1、RoleUser、昵称与头像按规则落库
		created, err := dao.NewVWUser().First(ctx, newUserID, "UserRoles")
		require.NoError(t, err)
		assert.Equal(t, account, created.Account, "preferred_username 清洗后作账号")
		assert.Empty(t, created.Password, "自动建号密码必须为空")
		assert.EqualValues(t, 1, created.State)
		assert.EqualValues(t, attr.RoleUser, created.CheckedGenre)
		assert.Equal(t, "新用户 昵称", created.Nickname)
		assert.Equal(t, "https://pic.example.com/a.png", created.AvatarURL)

		// user_roles（RoleUser）与 user_stats（FromPlatformID=OIDC）
		require.Len(t, created.UserRoles, 1)
		assert.EqualValues(t, attr.RoleUser, created.UserRoles[0].Genre)
		db := oidcTestDB(t)
		var stat model.UserStat
		require.NoError(t, db.Where("user_id = ?", newUserID).First(&stat).Error)
		assert.EqualValues(t, attr.UserFromPlatformOIDC, stat.FromPlatformID, "OIDC 建号应标 OIDC 来源平台")

		// 绑定行 + 默认角色授予 + 审计
		bind, err := dao.NewOIDCAccountBind().FirstByProviderSubject(ctx, provider.ID, subject)
		require.NoError(t, err)
		assert.Equal(t, newUserID, bind.UserID)
		assert.NotNil(t, bind.LastLoginAt, "建号登录成功后绑定行应带 last_login_at")

		require.Len(t, hook.calls(), 1, "应经 AdminRoleHook.BindRole 授默认角色")
		assert.Equal(t, bindCall{newUserID, 9}, hook.calls()[0])

		require.NotEmpty(t, producer.events)
		ev := producer.events[len(producer.events)-1]
		assert.Equal(t, objTypeBind, ev.ObjectType)
		assert.Equal(t, actionBindCreateUserBind, ev.ActionType)
		assert.Equal(t, fmt.Sprintf("%d", bind.ID), ev.ObjectID)
	})

	t.Run("account含非法字符被清洗", func(t *testing.T) {
		readyFixture(t)
		const (
			dirty    = "张三<script>!!"
			subject2 = "sub-dirty-account"
		)
		cleanupFlowArtifacts(t, []string{"script"}, []string{subject2})
		provider := newProvider(t, nil)

		fake := &oidc.FakeClient{IdentityVal: identityFixture(subject2, dirty, "dirty@example.com", true)}
		injectClient(t, fake)
		_, state := authorizeLoginForTest(t, ctx, provider.ID, defaultCallbackURI)

		result, err := loginCallback(ctx, &CallbackRequest{Code: "c", State: state})
		require.NoError(t, err)
		created, err := dao.NewVWUser().First(ctx, result.Token.Profile.ID)
		require.NoError(t, err)
		assert.Equal(t, "script", created.Account, "仅保留 [a-z0-9._-]")
		assert.True(t, accountPattern.MatchString(created.Account))
	})

	t.Run("email_claim建号取@前局部", func(t *testing.T) {
		readyFixture(t)
		const (
			subjectE = "sub-email-claim-create"
			acctE    = "mixed.user"
		)
		cleanupFlowArtifacts(t, []string{acctE}, []string{subjectE})
		provider := newProvider(t, func(in *CreateProviderRequest) { in.AccountClaim = "email" })

		fake := &oidc.FakeClient{IdentityVal: identityFixture(subjectE, "unrelated", acctE+"@example.com", true)}
		injectClient(t, fake)
		_, state := authorizeLoginForTest(t, ctx, provider.ID, defaultCallbackURI)

		result, err := loginCallback(ctx, &CallbackRequest{Code: "c", State: state})
		require.NoError(t, err)
		created, err := dao.NewVWUser().First(ctx, result.Token.Profile.ID)
		require.NoError(t, err)
		assert.Equal(t, acctE, created.Account, "email claim 建号取 @ 前局部（非拼接域名）")
	})

	t.Run("account超长中文清洗为空回落email局部", func(t *testing.T) {
		readyFixture(t)
		const (
			subject3 = "sub-long-cn"
			acct3    = "zh.long"
		)
		cleanupFlowArtifacts(t, []string{acct3}, []string{subject3})
		provider := newProvider(t, nil)

		identity := identityFixture(subject3, strings.Repeat("汉", 30), "zh.long@example.com", true)
		fake := &oidc.FakeClient{IdentityVal: identity, AuthorizeURL: "https://idp/auth"}
		injectClient(t, fake)
		_, state := authorizeLoginForTest(t, ctx, provider.ID, defaultCallbackURI)

		result, err := loginCallback(ctx, &CallbackRequest{Code: "c", State: state})
		require.NoError(t, err)
		created, err := dao.NewVWUser().First(ctx, result.Token.Profile.ID)
		require.NoError(t, err)
		assert.Equal(t, acct3, created.Account, "候选全部清洗为空时回落 email 局部")
	})

	t.Run("碰撞已有账号追加随机后缀", func(t *testing.T) {
		readyFixture(t)
		const (
			taken    = "taken"
			subject4 = "sub-collision"
		)
		cleanupFlowArtifacts(t, []string{taken}, []string{subject4})
		createFlowUser(t, taken, 1, attr.RoleUser, 0)
		provider := newProvider(t, nil)

		fake := &oidc.FakeClient{IdentityVal: identityFixture(subject4, "Taken", "taken@example.com", true)}
		injectClient(t, fake)
		_, state := authorizeLoginForTest(t, ctx, provider.ID, defaultCallbackURI)

		result, err := loginCallback(ctx, &CallbackRequest{Code: "c", State: state})
		require.NoError(t, err)
		created, err := dao.NewVWUser().First(ctx, result.Token.Profile.ID)
		require.NoError(t, err)

		assert.NotEqual(t, taken, created.Account, "不得占用已有账号")
		assert.Regexp(t, regexp.MustCompile(`^taken_[a-z0-9]{6}$`), created.Account,
			"撞名应追加 _ + 6 位小写字母数字: %s", created.Account)
		assert.LessOrEqual(t, utf8.RuneCountInString(created.Account), 31, "总长恒 ≤31（列宽 32）")
	})

	t.Run("碰撞已软删账号仍避开", func(t *testing.T) {
		readyFixture(t)
		const (
			gone     = "gone"
			subject5 = "sub-gone-collision"
		)
		cleanupFlowArtifacts(t, []string{gone}, []string{subject5})
		goneUser := createFlowUser(t, gone, 1, attr.RoleUser, 0)
		require.NoError(t, oidcTestDB(t).Delete(goneUser).Error, "软删账号占位")
		provider := newProvider(t, nil)

		fake := &oidc.FakeClient{IdentityVal: identityFixture(subject5, gone, "gone@example.com", true)}
		injectClient(t, fake)
		_, state := authorizeLoginForTest(t, ctx, provider.ID, defaultCallbackURI)

		result, err := loginCallback(ctx, &CallbackRequest{Code: "c", State: state})
		require.NoError(t, err)
		created, err := dao.NewVWUser().First(ctx, result.Token.Profile.ID)
		require.NoError(t, err)
		assert.Regexp(t, regexp.MustCompile(`^gone_[a-z0-9]{6}$`), created.Account,
			"软删账号名不可复用（全表唯一索引），应加后缀: %s", created.Account)
	})

	t.Run("nickname按rune截断与avatar超长留空", func(t *testing.T) {
		readyFixture(t)
		const (
			subject6 = "sub-truncate"
			acct6    = "trunc.user"
		)
		cleanupFlowArtifacts(t, []string{acct6}, []string{subject6})
		provider := newProvider(t, nil)

		identity := identityFixture(subject6, acct6, acct6+"@example.com", true)
		identity.Name = strings.Repeat("昵", 40)
		identity.Picture = "https://pic.example.com/" + strings.Repeat("a", 200)
		fake := &oidc.FakeClient{IdentityVal: identity, AuthorizeURL: "https://idp/auth"}
		injectClient(t, fake)
		_, state := authorizeLoginForTest(t, ctx, provider.ID, defaultCallbackURI)

		result, err := loginCallback(ctx, &CallbackRequest{Code: "c", State: state})
		require.NoError(t, err)
		created, err := dao.NewVWUser().First(ctx, result.Token.Profile.ID)
		require.NoError(t, err)
		assert.Equal(t, 32, utf8.RuneCountInString(created.Nickname), "昵称按 rune 截断 ≤32")
		assert.Empty(t, created.AvatarURL, "超 128 的头像地址应留空")
	})

	t.Run("auto_create_user=false拒11026且不建号", func(t *testing.T) {
		readyFixture(t)
		const subject7 = "sub-no-autocreate"
		cleanupFlowArtifacts(t, []string{"whatever.user"}, []string{subject7})
		provider := newProvider(t, func(in *CreateProviderRequest) {
			in.AutoCreateUser = false
			in.DefaultRoleID = 0
		})

		fake := &oidc.FakeClient{IdentityVal: identityFixture(subject7, "whatever.user", "w@example.com", true)}
		injectClient(t, fake)
		_, state := authorizeLoginForTest(t, ctx, provider.ID, defaultCallbackURI)

		_, err := loginCallback(ctx, &CallbackRequest{Code: "c", State: state})
		assert.True(t, xerror.IsXCode(err, moecode.OIDCUserNotBound), "实际: %v", err)

		var count int64
		require.NoError(t, oidcTestDB(t).Unscoped().Model(&model.User{}).Where("account = ?", "whatever.user").Count(&count).Error)
		assert.Zero(t, count, "被拒的登录不应残留建号数据")
	})

	t.Run("默认角色未配置经登录闸拒11028但账号已建", func(t *testing.T) {
		withMiniRedis(t)
		injectFlowRoleHook(t,
			func(_ context.Context, roleID uint) (bool, error) { return roleID == 9, nil },
			func(context.Context, uint) (bool, error) { return false, nil })
		// 闸拒绝（模拟 RBAC 判定无有效角色）
		injectLoginGate(t, func(context.Context, uint) bool { return false })

		const (
			subject8 = "sub-no-role"
			acct8    = "no.role"
		)
		cleanupFlowArtifacts(t, []string{acct8}, []string{subject8})
		provider := newProvider(t, nil)
		// 建后摘除默认角色（模拟角色被删/禁用后配置失效；服务层创建期会拦
		// DefaultRoleID=0，库里出现该态属运维漂移，登录链必须兜得住）
		require.NoError(t, oidcTestDB(t).Model(&model.OIDCProvider{}).
			Where("id = ?", provider.ID).Update("default_role_id", 0).Error)

		fake := &oidc.FakeClient{IdentityVal: identityFixture(subject8, acct8, "n@example.com", true)}
		injectClient(t, fake)
		_, state := authorizeLoginForTest(t, ctx, provider.ID, defaultCallbackURI)

		_, err := loginCallback(ctx, &CallbackRequest{Code: "c", State: state})
		assert.True(t, xerror.IsXCode(err, moecode.OIDCNoLoginRole), "实际: %v", err)

		// 账号已建但无有效角色：用户联系管理员前无法登录
		db := oidcTestDB(t)
		var count int64
		require.NoError(t, db.Unscoped().Model(&model.User{}).Where("account = ?", acct8).Count(&count).Error)
		assert.EqualValues(t, 1, count, "账号应已创建（提示联系管理员分配角色）")
	})

	t.Run("并发首登撞唯一索引自愈", func(t *testing.T) {
		readyFixture(t)
		const (
			subject9 = "sub-race"
			acct9    = "race_winner"
		)
		cleanupFlowArtifacts(t, []string{acct9}, []string{subject9})
		provider := newProvider(t, nil)

		fake := &oidc.FakeClient{IdentityVal: identityFixture(subject9, acct9, "race@example.com", true)}
		injectClient(t, fake)
		_, state := authorizeLoginForTest(t, ctx, provider.ID, defaultCallbackURI)

		// 并发对手窗口：唯一性预查之后、建号事务之前，另一请求已完成
		// 「建号+绑定」——对手经真实 DAO 插入；本路事务内 users 插入先行，
		// 实际先撞真实 users.account 唯一索引（与对手同账号基名），整事务
		// 回滚后复查既有绑定自愈（非绕过索引制造碰撞）
		db := oidcTestDB(t)
		beforeCreateUserBindHook = func(ctx context.Context) {
			winner := &model.User{
				Account:      acct9,
				Nickname:     "race-winner",
				State:        1,
				CheckedGenre: uint8(attr.RoleUser),
			}
			require.NoError(t, db.Create(winner).Error)
			require.NoError(t, db.Create(&model.UserRole{Genre: uint8(attr.RoleUser), UserID: winner.ID}).Error)
			require.NoError(t, db.Create(&model.UserStat{UserID: winner.ID}).Error)
			require.NoError(t, db.Create(&model.OIDCAccountBind{
				ProviderID: provider.ID, UserID: winner.ID, Subject: subject9,
				Username: acct9, BindAt: time.Now(),
			}).Error)
		}
		t.Cleanup(func() { beforeCreateUserBindHook = nil })

		result, err := loginCallback(ctx, &CallbackRequest{Code: "c", State: state})
		require.NoError(t, err, "撞唯一索引后应复查既有绑定自愈签发: %v", err)
		require.NotNil(t, result.Token)
		assert.Equal(t, ModeLogin, result.Mode)
		assert.Equal(t, "race-winner", result.Token.Profile.Name, "应签发给并发对手创建的用户")

		// 不遗留孤儿行：该 sub 只 1 条绑定、该账号只 1 行（败者事务已回滚）
		binds, err := dao.NewOIDCAccountBind().ListByUser(ctx, result.Token.Profile.ID)
		require.NoError(t, err)
		raceBinds := 0
		for _, b := range binds {
			if b.Subject == subject9 {
				raceBinds++
			}
		}
		assert.Equal(t, 1, raceBinds, "并发竞态后绑定恰一条")

		var userCount, statCount int64
		db.Unscoped().Model(&model.User{}).Where("account LIKE ?", acct9+"%").Count(&userCount)
		db.Unscoped().Model(&model.UserStat{}).Where("user_id = ?", result.Token.Profile.ID).Count(&statCount)
		assert.EqualValues(t, 1, userCount, "不得遗留败者孤儿用户行")
		assert.EqualValues(t, 1, statCount, "败者的统计行应随事务回滚")
	})

	t.Run("并发复查落空收敛业务码不裸透", func(t *testing.T) {
		readyFixture(t)
		const (
			subjectR2 = "sub-race-vanish"
			acctR2    = "vanish_base"
		)
		cleanupFlowArtifacts(t, []string{acctR2}, []string{subjectR2})
		provider := newProvider(t, nil)

		fake := &oidc.FakeClient{IdentityVal: identityFixture(subjectR2, acctR2, "race@example.com", true)}
		injectClient(t, fake)
		_, state := authorizeLoginForTest(t, ctx, provider.ID, defaultCallbackURI)

		// 对手只占账号、不落绑定：本路事务撞 users.account 唯一索引回滚后，
		// 复查 (provider, subject) 落空——折保存失败业务码而非 DB 层裸码
		db := oidcTestDB(t)
		beforeCreateUserBindHook = func(ctx context.Context) {
			winner := &model.User{
				Account:      acctR2,
				Nickname:     "vanish",
				State:        1,
				CheckedGenre: uint8(attr.RoleUser),
			}
			require.NoError(t, db.Create(winner).Error)
			require.NoError(t, db.Create(&model.UserStat{UserID: winner.ID}).Error)
		}
		t.Cleanup(func() { beforeCreateUserBindHook = nil })

		_, err := loginCallback(ctx, &CallbackRequest{Code: "c", State: state})
		require.Error(t, err, "唯一性预查与建号事务之间的并发窗口应触发败者复查")
		assert.False(t, xerror.IsXCode(err, xcode.DBRecordNotFound), "复查落空不得裸透 DB 层错误码: %v", err)
		assert.True(t, xerror.IsXCode(err, ecode.ErrorSavedData), "应折为保存失败业务码: %v", err)
	})
}

// SECTION: 4. 登录回调：按账号自动绑定路径

func TestCallbackLoginAutoBindByAccount(t *testing.T) {
	ctx := context.Background()
	const providerName = "flow-auto-bind"
	cleanupProvider(t, providerName)

	newProvider := func(t *testing.T, mutate func(*CreateProviderRequest)) *ProviderEntity {
		t.Helper()
		cleanupProvider(t, providerName)
		return createProviderForTest(t, ctx, providerName, func(in *CreateProviderRequest) {
			in.Enabled = true
			in.AutoBindByAccount = true
			in.AutoCreateUser = false
			if mutate != nil {
				mutate(in)
			}
		})
	}
	readyFixture := func(t *testing.T, isSuper func(context.Context, uint) (bool, error)) {
		t.Helper()
		withMiniRedis(t)
		injectFlowRoleHook(t,
			func(context.Context, uint) (bool, error) { return false, nil },
			isSuper)
		injectLoginGate(t, func(context.Context, uint) bool { return true })
	}
	runCallback := func(t *testing.T, provider *ProviderEntity, identity *oidc.Identity) (*CallbackResponse, error) {
		t.Helper()
		fake := &oidc.FakeClient{IdentityVal: identity, AuthorizeURL: "https://idp/auth"}
		injectClient(t, fake)
		_, state := authorizeLoginForTest(t, ctx, provider.ID, defaultCallbackURI)
		return loginCallback(ctx, &CallbackRequest{Code: "c", State: state})
	}

	t.Run("preferred_username匹配普通账号绑定并登录", func(t *testing.T) {
		readyFixture(t, func(context.Context, uint) (bool, error) { return false, nil })
		const (
			acct    = "matcher"
			subject = "sub-autobind"
		)
		cleanupFlowArtifacts(t, []string{acct}, []string{subject})
		producer := captureAudit(t)
		// 显式非种子 ID：testhelper 每进程派生全新空库——首个自增用户会落在
		// 平台种子超管位 id==1，被 ensureNotSuper 的 id==1 路拦截（-run 隔离
		// 运行下该用例首建用户，全量运行因先行用例垫高自增序而侥幸通过）
		matcher := createFlowUser(t, acct, 1, attr.RoleUser, 100)
		provider := newProvider(t, nil)

		result, err := runCallback(t, provider, identityFixture(subject, acct, "other@example.com", false))
		require.NoError(t, err)
		assert.Equal(t, ModeLogin, result.Mode)
		require.NotNil(t, result.Token)
		assert.Equal(t, matcher.ID, result.Token.Profile.ID)

		bind, ferr := dao.NewOIDCAccountBind().FirstByProviderSubject(ctx, provider.ID, subject)
		require.NoError(t, ferr)
		assert.Equal(t, matcher.ID, bind.UserID)
		assert.NotNil(t, bind.LastLoginAt, "自动绑定登录成功后绑定行应带 last_login_at")

		require.NotEmpty(t, producer.events)
		ev := producer.events[len(producer.events)-1]
		assert.Equal(t, actionBindAutoBind, ev.ActionType)
		assert.Equal(t, objTypeBind, ev.ObjectType)
	})

	t.Run("email未验证不自动匹配", func(t *testing.T) {
		readyFixture(t, func(context.Context, uint) (bool, error) { return false, nil })
		const (
			acct    = "mail.user@example.com"
			subject = "sub-mail-unverified"
		)
		cleanupFlowArtifacts(t, []string{acct}, []string{subject})
		createFlowUser(t, acct, 1, attr.RoleUser, 0) // 本地账号恰为该邮箱
		provider := newProvider(t, func(in *CreateProviderRequest) { in.AccountClaim = "email" })

		// email 未验证：即使账号恰为该邮箱也绝不自动绑定（防抢注接管）
		result, err := runCallback(t, provider,
			identityFixture(subject, "unrelated", acct, false))
		assert.True(t, xerror.IsXCode(err, moecode.OIDCUserNotBound), "未验证邮箱应不匹配并拒绝: %v", err)
		assert.Nil(t, result)

		_, ferr := dao.NewOIDCAccountBind().FirstByProviderSubject(ctx, provider.ID, subject)
		assert.Error(t, ferr, "不得留下绑定行")
	})

	t.Run("email已验证匹配", func(t *testing.T) {
		readyFixture(t, func(context.Context, uint) (bool, error) { return false, nil })
		const (
			acct    = "mail.ok@example.com"
			subject = "sub-mail-verified"
		)
		cleanupFlowArtifacts(t, []string{acct}, []string{subject})
		mailer := createFlowUser(t, acct, 1, attr.RoleUser, 0)
		provider := newProvider(t, func(in *CreateProviderRequest) { in.AccountClaim = "email" })

		result, err := runCallback(t, provider,
			identityFixture(subject, "unrelated", acct, true))
		require.NoError(t, err)
		assert.Equal(t, mailer.ID, result.Token.Profile.ID)
	})

	t.Run("命中id1拒绝11030", func(t *testing.T) {
		readyFixture(t, func(context.Context, uint) (bool, error) { return false, nil })
		const (
			acct    = "seed_super"
			subject = "sub-id1"
		)
		cleanupFlowArtifacts(t, []string{acct}, []string{subject})
		createFlowUser(t, acct, 1, attr.RoleUser, 1) // 显式占住 id==1（平台种子超管位）
		provider := newProvider(t, nil)

		_, err := runCallback(t, provider, identityFixture(subject, acct, "s@example.com", true))
		assert.True(t, xerror.IsXCode(err, moecode.OIDCAutoBindSuperDenied), "id==1 不得自动关联: %v", err)
	})

	t.Run("命中RoleSuper拒绝11030", func(t *testing.T) {
		readyFixture(t, func(context.Context, uint) (bool, error) { return false, nil })
		const (
			acct    = "genre_super"
			subject = "sub-genre-super"
		)
		cleanupFlowArtifacts(t, []string{acct}, []string{subject})
		createFlowUser(t, acct, 1, attr.RoleSuper, 0)
		provider := newProvider(t, nil)

		_, err := runCallback(t, provider, identityFixture(subject, acct, "s@example.com", true))
		assert.True(t, xerror.IsXCode(err, moecode.OIDCAutoBindSuperDenied), "genre 超管不得自动关联: %v", err)
	})

	t.Run("命中RBAC非种子super角色拒绝11030", func(t *testing.T) {
		readyFixture(t, func(context.Context, uint) (bool, error) { return true, nil })
		const (
			acct    = "rbac_super"
			subject = "sub-rbac-super"
		)
		cleanupFlowArtifacts(t, []string{acct}, []string{subject})
		createFlowUser(t, acct, 1, attr.RoleUser, 0) // genre 与 id 都普通：仅 RBAC super
		provider := newProvider(t, nil)

		_, err := runCallback(t, provider, identityFixture(subject, acct, "s@example.com", true))
		assert.True(t, xerror.IsXCode(err, moecode.OIDCAutoBindSuperDenied),
			"持 RBAC super 的子管理员不得自动关联: %v", err)
	})

	t.Run("UserRoles含super仅CheckedGenre为user也拒绝11030", func(t *testing.T) {
		// 多角色用户「当前选择」为普通角色不豁免：UserRoles 汇总含 super 即拒
		//（只查 CheckedGenre 会被绕过）
		readyFixture(t, func(context.Context, uint) (bool, error) { return false, nil })
		const (
			acct    = "multi_genre_super"
			subject = "sub-multi-genre-super"
		)
		cleanupFlowArtifacts(t, []string{acct}, []string{subject})
		target := createFlowUser(t, acct, 1, attr.RoleUser, 0)
		require.NoError(t, oidcTestDB(t).Create(&model.UserRole{
			Genre:  uint8(attr.RoleSuper),
			UserID: target.ID,
		}).Error, "追加 super 角色行（CheckedGenre 仍为 user）")
		provider := newProvider(t, nil)

		_, err := runCallback(t, provider, identityFixture(subject, acct, "s@example.com", true))
		assert.True(t, xerror.IsXCode(err, moecode.OIDCAutoBindSuperDenied),
			"UserRoles 含 super 的用户不得自动关联: %v", err)
	})

	t.Run("CheckedGenre指向super但user_roles缺行脏数据拒绝11030", func(t *testing.T) {
		// CurrentRole 兜底路：Genres/RBAC 钩子都看不到 super，CheckedGenre
		// 侧指向必须独立拦下（脏数据/角色被摘后 checked 残留）
		readyFixture(t, func(context.Context, uint) (bool, error) { return false, nil })
		const (
			acct    = "checked_super_dirty"
			subject = "sub-checked-super-dirty"
		)
		cleanupFlowArtifacts(t, []string{acct}, []string{subject})
		dirty := createFlowUser(t, acct, 1, attr.RoleSuper, 0)
		require.NoError(t, oidcTestDB(t).
			Where("user_id = ? AND genre = ?", dirty.ID, uint8(attr.RoleSuper)).
			Delete(&model.UserRole{}).Error, "抹掉 super 角色行制造脏数据")
		provider := newProvider(t, nil)

		_, err := runCallback(t, provider, identityFixture(subject, acct, "s@example.com", true))
		assert.True(t, xerror.IsXCode(err, moecode.OIDCAutoBindSuperDenied),
			"CheckedGenre 指向 super 的脏数据不得自动关联: %v", err)
	})

	t.Run("IsSuper查询报错fail-secure拒绝11030", func(t *testing.T) {
		readyFixture(t, func(context.Context, uint) (bool, error) {
			return false, errors.New("rbac db down")
		})
		const (
			acct    = "fail_secure"
			subject = "sub-fail-secure"
		)
		cleanupFlowArtifacts(t, []string{acct}, []string{subject})
		createFlowUser(t, acct, 1, attr.RoleUser, 0)
		provider := newProvider(t, nil)

		_, err := runCallback(t, provider, identityFixture(subject, acct, "s@example.com", true))
		assert.True(t, xerror.IsXCode(err, moecode.OIDCAutoBindSuperDenied), "查询失败必须按拒绝处理: %v", err)
	})

	t.Run("目标账号已绑定该身份源其他sub拒11025", func(t *testing.T) {
		readyFixture(t, func(context.Context, uint) (bool, error) { return false, nil })
		const (
			acct     = "dup_target"
			subject  = "sub-dup-other"
			subject2 = "sub-dup-second"
		)
		cleanupFlowArtifacts(t, []string{acct}, []string{subject, subject2})
		target := createFlowUser(t, acct, 1, attr.RoleUser, 0)
		provider := newProvider(t, nil)
		createTestBind(t, oidcTestDB(t), provider.ID, target.ID, subject)

		_, err := runCallback(t, provider, identityFixture(subject2, acct, "d@example.com", true))
		assert.True(t, xerror.IsXCode(err, moecode.OIDCAlreadyBound), "实际: %v", err)
	})

	t.Run("自动匹配既有账号空邮箱回填", func(t *testing.T) {
		readyFixture(t, func(context.Context, uint) (bool, error) { return false, nil })
		const (
			acct    = "backfill_target"
			subject = "sub-autobind-backfill"
		)
		cleanupFlowArtifacts(t, []string{acct}, []string{subject})
		target := createFlowUser(t, acct, 1, attr.RoleUser, 0) // Email 缺省空串
		provider := newProvider(t, nil)

		result, err := runCallback(t, provider, identityFixture(subject, acct, "backfill@example.com", false))
		require.NoError(t, err, "邮箱回填不得阻塞登录")
		require.NotNil(t, result.Token)
		assert.Equal(t, target.ID, result.Token.Profile.ID)

		loaded, ferr := dao.NewVWUser().First(ctx, target.ID)
		require.NoError(t, ferr)
		assert.Equal(t, "backfill@example.com", loaded.Email, "自动匹配进的既有账号空邮箱应由登录静默补填")
	})

	t.Run("自动匹配既有账号已有邮箱不覆盖", func(t *testing.T) {
		readyFixture(t, func(context.Context, uint) (bool, error) { return false, nil })
		const (
			acct    = "keepmail_target"
			subject = "sub-autobind-keepmail"
		)
		cleanupFlowArtifacts(t, []string{acct}, []string{subject})
		target := createFlowUser(t, acct, 1, attr.RoleUser, 0)
		require.NoError(t, oidcTestDB(t).Model(&model.User{}).
			Where("id = ?", target.ID).Update("email", "keep@example.com").Error)
		provider := newProvider(t, nil)

		result, err := runCallback(t, provider, identityFixture(subject, acct, "intruder@example.com", false))
		require.NoError(t, err)
		require.NotNil(t, result.Token)
		assert.Equal(t, target.ID, result.Token.Profile.ID)

		loaded, ferr := dao.NewVWUser().First(ctx, target.ID)
		require.NoError(t, ferr)
		assert.Equal(t, "keep@example.com", loaded.Email, "自动匹配路径已有邮箱同样不得被身份源邮箱覆盖")
	})
}

// SECTION: 5. 绑定回调与 CSRF 防线

func TestCallbackBindPurposeAndCSRF(t *testing.T) {
	ctx := context.Background()
	const providerName = "flow-bind-purpose"
	cleanupProvider(t, providerName)

	readyFixture := func(t *testing.T) *ProviderEntity {
		t.Helper()
		withMiniRedis(t)
		cleanupProvider(t, providerName)
		return createProviderForTest(t, ctx, providerName, func(in *CreateProviderRequest) { in.Enabled = true })
	}
	authorizeBind := func(t *testing.T, provider *ProviderEntity, userID uint) string {
		t.Helper()
		fake := &oidc.FakeClient{AuthorizeURL: "https://idp/auth"}
		injectClient(t, fake)
		resp, err := new(Service).AuthorizeBind(ctx, userID, &AuthorizeBindRequest{
			ProviderID: provider.ID, RedirectURI: defaultCallbackURI,
		}, redirectOrigin(defaultCallbackURI), redirectHost(defaultCallbackURI))
		require.NoError(t, err)
		require.NotEmpty(t, resp.AuthorizeURL)
		return flowClient(t).AuthorizeCalls[0].State
	}

	t.Run("AuthorizeBind写入bind载荷", func(t *testing.T) {
		const acct = "binder"
		cleanupFlowArtifacts(t, []string{acct}, nil)
		binder := createFlowUser(t, acct, 1, attr.RoleUser, 0)
		provider := readyFixture(t)

		state := authorizeBind(t, provider, binder.ID)
		payload, err := GetState(ctx, state)
		require.NoError(t, err)
		require.NotNil(t, payload)
		assert.Equal(t, purposeBind, payload.Purpose)
		assert.Equal(t, binder.ID, payload.BindUserID)
		assert.Equal(t, provider.ID, payload.ProviderID)
	})

	t.Run("发起绑定时已绑定直接拒11025", func(t *testing.T) {
		const (
			acct    = "authz_bound"
			subject = "sub-authz-bound"
		)
		cleanupFlowArtifacts(t, []string{acct}, []string{subject})
		binder := createFlowUser(t, acct, 1, attr.RoleUser, 0)
		provider := readyFixture(t)
		createTestBind(t, oidcTestDB(t), provider.ID, binder.ID, subject)

		fake := &oidc.FakeClient{AuthorizeURL: "https://idp/auth"}
		injectClient(t, fake)
		_, err := new(Service).AuthorizeBind(ctx, binder.ID, &AuthorizeBindRequest{
			ProviderID: provider.ID, RedirectURI: defaultCallbackURI,
		}, redirectOrigin(defaultCallbackURI), redirectHost(defaultCallbackURI))
		assert.True(t, xerror.IsXCode(err, moecode.OIDCAlreadyBound), "已绑定用户不得再次发起绑定: %v", err)
	})

	t.Run("Token过期401不消耗state重试成功", func(t *testing.T) {
		const (
			acct    = "binder401"
			subject = "sub-bind-retry"
		)
		cleanupFlowArtifacts(t, []string{acct}, []string{subject})
		binder := createFlowUser(t, acct, 1, attr.RoleUser, 0)
		provider := readyFixture(t)
		state := authorizeBind(t, provider, binder.ID)

		// 第一发：Bearer 过期（resolver 401 语义）——state 必须原样保留
		expired := xerror.NewXCode(xcode.Unauthorized, "token expired")
		svc := new(Service)
		_, err := svc.HandleCallback(ctx, &CallbackRequest{Code: "c", State: state},
			func() (uint, error) { return 0, expired })
		require.Error(t, err)
		assert.True(t, xerror.IsXCode(err, xcode.Unauthorized), "401 语义应原样上抛: %v", err)
		assert.True(t, stateKeyExists(t, mustMiniRedis(t), state), "401 后 state 不得被消耗（前端刷新重试依据）")

		// 第二发：刷新后的有效令牌解析出正确归属——GETDEL 完成绑定
		fake := &oidc.FakeClient{IdentityVal: identityFixture(subject, "bind.user", "bind@example.com", true)}
		injectClient(t, fake)
		producer := captureAudit(t)
		result, err := bindCallback(asUser(ctx, binder.ID), &CallbackRequest{Code: "c", State: state}, binder.ID)
		require.NoError(t, err)
		require.NotNil(t, result)
		assert.Equal(t, ModeBind, result.Mode)
		require.NotNil(t, result.Binding)
		assert.Equal(t, binder.ID, result.Binding.UserID)
		assert.Equal(t, subject, result.Binding.Subject)

		assert.False(t, stateKeyExists(t, mustMiniRedis(t), state), "绑定成功后 state 应被原子消费")
		bind, ferr := dao.NewOIDCAccountBind().FirstByProviderSubject(ctx, provider.ID, subject)
		require.NoError(t, ferr)
		assert.Equal(t, binder.ID, bind.UserID)

		require.NotEmpty(t, producer.events)
		ev := producer.events[len(producer.events)-1]
		assert.Equal(t, actionBindCreate, ev.ActionType)
		assert.Equal(t, objTypeBind, ev.ObjectType)
		assert.Equal(t, fmt.Sprintf("%d", bind.ID), ev.ObjectID)
		assert.Equal(t, binder.ID, ev.ActorID, "绑定操作者取自请求上下文")
	})

	t.Run("BindCSRF删除state并拒11035", func(t *testing.T) {
		const (
			acctA   = "csrf_binder"
			acctB   = "csrf_other"
			subject = "sub-csrf"
		)
		cleanupFlowArtifacts(t, []string{acctA, acctB}, []string{subject})
		binder := createFlowUser(t, acctA, 1, attr.RoleUser, 0)
		other := createFlowUser(t, acctB, 1, attr.RoleUser, 0)
		provider := readyFixture(t)
		state := authorizeBind(t, provider, binder.ID)

		fake := &oidc.FakeClient{IdentityVal: identityFixture(subject, "csrf.user", "csrf@example.com", true)}
		injectClient(t, fake)

		_, err := bindCallback(ctx, &CallbackRequest{Code: "c", State: state}, other.ID)
		assert.True(t, xerror.IsXCode(err, moecode.OIDCStateUserMismatch), "归属不符必须 11035: %v", err)
		assert.False(t, stateKeyExists(t, mustMiniRedis(t), state), "CSRF 场景应作废 state（不触发无辜用户令牌刷新）")

		_, ferr := dao.NewOIDCAccountBind().FirstByProviderSubject(ctx, provider.ID, subject)
		assert.Error(t, ferr, "CSRF 场景不得落绑定")
	})

	t.Run("sub已被他人绑定拒11025", func(t *testing.T) {
		const (
			acctA   = "conflict_a"
			acctB   = "conflict_b"
			subject = "sub-taken"
		)
		cleanupFlowArtifacts(t, []string{acctA, acctB}, []string{subject})
		binder := createFlowUser(t, acctA, 1, attr.RoleUser, 0)
		other := createFlowUser(t, acctB, 1, attr.RoleUser, 0)
		provider := readyFixture(t)
		createTestBind(t, oidcTestDB(t), provider.ID, other.ID, subject)
		state := authorizeBind(t, provider, binder.ID)

		fake := &oidc.FakeClient{IdentityVal: identityFixture(subject, "taken.user", "taken@example.com", true)}
		injectClient(t, fake)
		_, err := bindCallback(ctx, &CallbackRequest{Code: "c", State: state}, binder.ID)
		assert.True(t, xerror.IsXCode(err, moecode.OIDCAlreadyBound), "实际: %v", err)
	})

	t.Run("当前用户已绑定该身份源拒11025", func(t *testing.T) {
		const (
			acct     = "rebind_user"
			subject  = "sub-rebind-first"
			subject2 = "sub-rebind-second"
		)
		cleanupFlowArtifacts(t, []string{acct}, []string{subject, subject2})
		binder := createFlowUser(t, acct, 1, attr.RoleUser, 0)
		provider := readyFixture(t)
		// 先发起（发起时未绑定），授权等待期间用户经他处绑定了该身份源——
		// 回调侧再拦（发起侧拦截是 AuthorizeBind 的另一条用例语义）
		state := authorizeBind(t, provider, binder.ID)
		createTestBind(t, oidcTestDB(t), provider.ID, binder.ID, subject)

		fake := &oidc.FakeClient{IdentityVal: identityFixture(subject2, "another.user", "another@example.com", true)}
		injectClient(t, fake)
		_, err := bindCallback(ctx, &CallbackRequest{Code: "c", State: state}, binder.ID)
		assert.True(t, xerror.IsXCode(err, moecode.OIDCAlreadyBound), "同一用户重复绑定同身份源应 11025: %v", err)
	})
}

// SECTION: 6. 首登自动建号默认角色兜底与邮箱同步

func TestOIDCAutoCreateFallbackToHookDefaultRole(t *testing.T) {
	ctx := context.Background()
	const (
		providerName = "flow-fallback-role"
		account      = "fallback.user"
		subject      = "sub-fallback-role"
	)
	cleanupProvider(t, providerName)

	// 创建期拦截 DefaultRoleID=0（自动建号必须有可用默认角色，经角色钩子
	// 裁决）：先带占位角色建号，再直改库摘成 0——库里 0 值属运维漂移形态，
	// 登录链必须兜得住（同「默认角色未配置」用例口径）
	newProvider := func(t *testing.T) *ProviderEntity {
		t.Helper()
		cleanupProvider(t, providerName)
		return createProviderForTest(t, ctx, providerName, func(in *CreateProviderRequest) {
			in.Enabled = true
			in.AutoCreateUser = true
			in.DefaultRoleID = 9
		})
	}
	stripDefaultRole := func(t *testing.T, providerID uint) {
		t.Helper()
		require.NoError(t, oidcTestDB(t).Model(&model.OIDCProvider{}).
			Where("id = ?", providerID).Update("default_role_id", 0).Error)
	}
	runLogin := func(t *testing.T, provider *ProviderEntity) (*CallbackResponse, error) {
		t.Helper()
		fake := &oidc.FakeClient{
			IdentityVal:  identityFixture(subject, account, account+"@example.com", true),
			AuthorizeURL: "https://idp/auth",
		}
		injectClient(t, fake)
		_, state := authorizeLoginForTest(t, ctx, provider.ID, defaultCallbackURI)
		return loginCallback(ctx, &CallbackRequest{Code: "c", State: state})
	}

	t.Run("兜底回调返回角色ID则绑定并签发", func(t *testing.T) {
		withMiniRedis(t)
		rec := injectFlowRoleHookWithFallback(t,
			func(_ context.Context, roleID uint) (bool, error) { return roleID == 9, nil },
			func(context.Context, uint) (bool, error) { return false, nil },
			func(context.Context) (uint, error) { return 2, nil })
		injectLoginGate(t, func(context.Context, uint) bool { return true })
		cleanupFlowArtifacts(t, []string{account}, []string{subject})
		provider := newProvider(t)
		stripDefaultRole(t, provider.ID)

		result, err := runLogin(t, provider)
		require.NoError(t, err)
		assert.Equal(t, ModeLogin, result.Mode)
		require.NotNil(t, result.Token)
		newUserID := result.Token.Profile.ID
		assert.NotZero(t, newUserID)

		require.Len(t, rec.calls(), 1, "未配显式默认角色时应经 FallbackDefaultRoleID 兜底授角色")
		assert.Equal(t, bindCall{newUserID, 2}, rec.calls()[0], "兜底授予的应是兜底回调返回的角色 ID")
	})

	t.Run("兜底回调返回零值仍拒11028且账号已建", func(t *testing.T) {
		withMiniRedis(t)
		rec := injectFlowRoleHookWithFallback(t,
			func(_ context.Context, roleID uint) (bool, error) { return roleID == 9, nil },
			func(context.Context, uint) (bool, error) { return false, nil },
			func(context.Context) (uint, error) { return 0, nil })
		// 不注入登录闸：出厂超管判定（genre user 不放行）→ 11028
		cleanupFlowArtifacts(t, []string{account}, []string{subject})
		provider := newProvider(t)
		stripDefaultRole(t, provider.ID)

		_, err := runLogin(t, provider)
		assert.True(t, xerror.IsXCode(err, moecode.OIDCNoLoginRole), "实际: %v", err)
		assert.Empty(t, rec.calls(), "兜底回调返回零值不得绑定任何角色")

		var count int64
		oidcTestDB(t).Unscoped().Model(&model.User{}).Where("account = ?", account).Count(&count)
		assert.EqualValues(t, 1, count, "账号应已创建（提示联系管理员分配角色）")
	})

	t.Run("兜底回调有效但BindRole失败仍拒11028无崩溃", func(t *testing.T) {
		withMiniRedis(t)
		// 兜底返回有效角色 id，但 BindRole 失败（模拟目标角色停用/已删不可绑）
		// ——授予失败不连坐建号，登录资格闸拒绝（11028）
		registry.RegisterAdminRoleHook(registry.AdminRoleHook{
			CheckDefaultRole: func(_ context.Context, roleID uint) (bool, error) {
				return roleID == 9 || roleID == 2, nil
			},
			BindRole:              func(context.Context, uint, uint) error { return errors.New("role not bindable") },
			IsSuper:               func(context.Context, uint) (bool, error) { return false, nil },
			FallbackDefaultRoleID: func(context.Context) (uint, error) { return 2, nil },
		})
		t.Cleanup(registry.ResetForTest)
		// 不注入登录闸：出厂超管判定（genre user 不放行）→ 11028
		cleanupFlowArtifacts(t, []string{account}, []string{subject})
		provider := newProvider(t)
		stripDefaultRole(t, provider.ID)

		result, err := runLogin(t, provider)
		assert.True(t, xerror.IsXCode(err, moecode.OIDCNoLoginRole), "BindRole 失败应被资格闸拒 11028，got %v", err)
		assert.Nil(t, result, "被拒登录不签发 token")

		// 无半态残留：账号与绑定已建（授予失败不连坐回滚）、仍无管理端角色
		// 可登录（资格闸兜底拒绝）
		db := oidcTestDB(t)
		var userCnt, bindCnt int64
		db.Unscoped().Model(&model.User{}).Where("account = ?", account).Count(&userCnt)
		db.Unscoped().Model(&model.OIDCAccountBind{}).Where("subject = ?", subject).Count(&bindCnt)
		assert.EqualValues(t, 1, userCnt, "账号应已创建（授予失败不回滚建号）")
		assert.EqualValues(t, 1, bindCnt, "绑定行应已落库")
	})
}

func TestOIDCAutoCreateExplicitDefaultRoleOverridesFallback(t *testing.T) {
	ctx := context.Background()
	const (
		providerName = "flow-explicit-role"
		account      = "explicit.user"
		subject      = "sub-explicit-role"
	)
	cleanupProvider(t, providerName)

	withMiniRedis(t)
	fallbackCalls := 0
	rec := injectFlowRoleHookWithFallback(t,
		func(_ context.Context, roleID uint) (bool, error) { return roleID == 3, nil },
		func(context.Context, uint) (bool, error) { return false, nil },
		func(context.Context) (uint, error) { fallbackCalls++; return 2, nil })
	injectLoginGate(t, func(context.Context, uint) bool { return true })
	cleanupFlowArtifacts(t, []string{account}, []string{subject})
	provider := createProviderForTest(t, ctx, providerName, func(in *CreateProviderRequest) {
		in.Enabled = true
		in.AutoCreateUser = true
		in.DefaultRoleID = 3
	})

	fake := &oidc.FakeClient{
		IdentityVal:  identityFixture(subject, account, account+"@example.com", true),
		AuthorizeURL: "https://idp/auth",
	}
	injectClient(t, fake)
	_, state := authorizeLoginForTest(t, ctx, provider.ID, defaultCallbackURI)
	result, err := loginCallback(ctx, &CallbackRequest{Code: "c", State: state})
	require.NoError(t, err)
	require.NotNil(t, result.Token)
	newUserID := result.Token.Profile.ID

	require.Len(t, rec.calls(), 1)
	assert.Equal(t, bindCall{newUserID, 3}, rec.calls()[0], "显式 DefaultRoleID 优先绑定")
	assert.Zero(t, fallbackCalls, "显式 DefaultRoleID 已配置时不得调用兜底回调")
}

func TestOIDCSyncsEmailOnCreateAndBackfillsEmptyOnly(t *testing.T) {
	ctx := context.Background()
	const (
		providerName = "flow-email-sync"
		account      = "email.sync"
		subject      = "sub-email-sync"
	)
	cleanupProvider(t, providerName)

	readyFixture := func(t *testing.T) *ProviderEntity {
		t.Helper()
		withMiniRedis(t)
		injectFlowRoleHook(t,
			func(_ context.Context, roleID uint) (bool, error) { return roleID == 9, nil },
			func(context.Context, uint) (bool, error) { return false, nil })
		injectLoginGate(t, func(context.Context, uint) bool { return true })
		cleanupProvider(t, providerName)
		return createProviderForTest(t, ctx, providerName, func(in *CreateProviderRequest) {
			in.Enabled = true
			in.AutoCreateUser = true
			in.DefaultRoleID = 9
		})
	}
	runLogin := func(t *testing.T, provider *ProviderEntity, sub, email string) (*CallbackResponse, error) {
		t.Helper()
		fake := &oidc.FakeClient{
			IdentityVal:  identityFixture(sub, account, email, true),
			AuthorizeURL: "https://idp/auth",
		}
		injectClient(t, fake)
		_, state := authorizeLoginForTest(t, ctx, provider.ID, defaultCallbackURI)
		return loginCallback(ctx, &CallbackRequest{Code: "c", State: state})
	}
	loadedEmail := func(t *testing.T, userID uint) string {
		t.Helper()
		user, err := dao.NewVWUser().First(ctx, userID)
		require.NoError(t, err)
		return user.Email
	}

	t.Run("自动建号写入身份源邮箱", func(t *testing.T) {
		provider := readyFixture(t)
		cleanupFlowArtifacts(t, []string{account}, []string{subject})

		result, err := runLogin(t, provider, subject, "created@example.com")
		require.NoError(t, err)
		require.NotNil(t, result.Token)
		assert.Equal(t, "created@example.com", loadedEmail(t, result.Token.Profile.ID),
			"自动建号应把 identity.Email 写入 users.email")
	})

	t.Run("既有账号邮箱为空时登录静默回填", func(t *testing.T) {
		provider := readyFixture(t)
		cleanupFlowArtifacts(t, []string{account}, []string{subject})
		user := createFlowUser(t, account, 1, attr.RoleUser, 0) // Email 缺省空串
		createTestBind(t, oidcTestDB(t), provider.ID, user.ID, subject)

		result, err := runLogin(t, provider, subject, "backfill@example.com")
		require.NoError(t, err, "邮箱回填不得阻塞登录")
		require.NotNil(t, result.Token)
		assert.Equal(t, "backfill@example.com", loadedEmail(t, user.ID), "空邮箱应由登录静默补填")
	})

	t.Run("既有账号已有邮箱登录不覆盖", func(t *testing.T) {
		provider := readyFixture(t)
		cleanupFlowArtifacts(t, []string{account}, []string{subject})
		user := createFlowUser(t, account, 1, attr.RoleUser, 0)
		require.NoError(t, oidcTestDB(t).Model(&model.User{}).
			Where("id = ?", user.ID).Update("email", "keep@example.com").Error)
		createTestBind(t, oidcTestDB(t), provider.ID, user.ID, subject)

		result, err := runLogin(t, provider, subject, "intruder@example.com")
		require.NoError(t, err)
		require.NotNil(t, result.Token)
		assert.Equal(t, "keep@example.com", loadedEmail(t, user.ID), "已有邮箱不得被身份源邮箱覆盖")
	})

	t.Run("资格闸拒绝11028不回填空邮箱", func(t *testing.T) {
		provider := readyFixture(t)
		cleanupFlowArtifacts(t, []string{account}, []string{subject})
		user := createFlowUser(t, account, 1, attr.RoleUser, 0) // Email 缺省空串
		createTestBind(t, oidcTestDB(t), provider.ID, user.ID, subject)
		// 闸改拒绝：回填在登录签发成功之后——被拒登录不得写资料
		injectLoginGate(t, func(context.Context, uint) bool { return false })

		_, err := runLogin(t, provider, subject, "rejected@example.com")
		assert.True(t, xerror.IsXCode(err, moecode.OIDCNoLoginRole), "实际: %v", err)
		assert.Empty(t, loadedEmail(t, user.ID), "资格闸拒绝的登录不得回填空邮箱")

		// 同「通过后刷新」口径：被拒登录不推进绑定行的 last_login_at
		bind, ferr := dao.NewOIDCAccountBind().FirstByProviderSubject(ctx, provider.ID, subject)
		require.NoError(t, ferr)
		assert.Nil(t, bind.LastLoginAt, "登录被拒后 last_login_at 应保持空")
	})
}
