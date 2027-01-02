package helper

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"runtime"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	accountmw "server-api/modules/account/internal/middleware"
)

func handlerName(h gin.HandlerFunc) string {
	return runtime.FuncForPC(reflect.ValueOf(h).Pointer()).Name()
}

func assertGuardHead(t *testing.T, chain []gin.HandlerFunc, jwtName string) {
	t.Helper()
	require.GreaterOrEqual(t, len(chain), 3, "守卫链应至少包含标记环、RESTFul 与 JWT 三件")
	assert.Equal(t,
		reflect.ValueOf(accountmw.ProtectedRouteMark).Pointer(),
		reflect.ValueOf(chain[0]).Pointer(),
		"守卫链首环应为 ProtectedRouteMark",
	)
	assert.Contains(t, handlerName(chain[2]), jwtName, "第 3 件应为预期形态的 JWT 中间件")

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	chain[0](c)
	assert.True(t, c.GetBool(accountmw.ProtectedRouteKey), "执行首环后应写入受保护路由标记")
}

func TestGuardChainMarksProtectedRoute(t *testing.T) {
	orig := global.Config().App.SessionMode
	t.Cleanup(func() {
		global.Config().App.SessionMode = orig
		ResetSessionModeForTest()
	})

	global.Config().App.SessionMode = SessionModeStateless
	ResetSessionModeForTest()

	assertGuardHead(t, AdminGuard(), "JWTWith")
	assertGuardHead(t, UserGuard(), "JWTWith")
}

func TestStatefulGuardChainMarksProtectedRoute(t *testing.T) {
	orig := global.Config().App.SessionMode
	t.Cleanup(func() {
		global.Config().App.SessionMode = orig
		ResetSessionModeForTest()
	})

	global.Config().App.SessionMode = SessionModeStateful
	ResetSessionModeForTest()

	assertGuardHead(t, AdminGuard(), "JWTStatefulWith")
	assertGuardHead(t, UserGuard(), "JWTStatefulWith")
}

// TestStatefulGuardsFailFastWhenRedisDisabled stateful 守卫挂载期 fail-fast
// 契约：会话客户端未装配（Redis 未启用）时守卫构造 panic 拒绝挂载——与
// 登录/刷新链的 ErrSessionRedisDisabled 同一契约、无内存降级（降级即登录态
// 全失守）；配置断开在启动挂载期即报，而非请求期才暴露。
func TestStatefulGuardsFailFastWhenRedisDisabled(t *testing.T) {
	orig := global.Config().App.SessionMode
	t.Cleanup(func() {
		global.Config().App.SessionMode = orig
		ResetSessionModeForTest()
	})

	global.Config().App.SessionMode = SessionModeStateful
	ResetSessionModeForTest()

	unregisterSessionClientForTest(t, global.RedisSessionAdmin)
	require.Panics(t, func() { AdminGuard() }, "stateful 管理端守卫在会话 Redis 未装配时应挂载期 fail-fast")

	unregisterSessionClientForTest(t, global.RedisSessionUser)
	require.Panics(t, func() { UserGuard() }, "stateful 用户端守卫在会话 Redis 未装配时应挂载期 fail-fast")
}

func TestGuardChainCacheTailGated(t *testing.T) {
	origAdminCache := global.Config().Server.Admin.Cache
	origUserCache := global.Config().Server.User.Cache
	t.Cleanup(func() {
		global.Config().Server.Admin.Cache = origAdminCache
		global.Config().Server.User.Cache = origUserCache
		accountmw.ResetHTTPCacheForTest()
	})
	accountmw.ResetHTTPCacheForTest()

	global.Config().Server.Admin.Cache = config.HTTPCacheConfig{}
	global.Config().Server.User.Cache = config.HTTPCacheConfig{}
	adminLen := len(AdminGuard())
	userLen := len(UserGuard())

	mr := miniredis.RunT(t)
	global.Config().Server.Admin.Cache = config.HTTPCacheConfig{
		Enabled: true,
		Addr:    mr.Addr(),
		Rules:   []config.HTTPCacheRule{{Path: "/admin/account/users"}},
	}

	withCache := AdminGuard()
	require.Len(t, withCache, adminLen+1, "启用且含受保护规则时管理端守卫链应追加缓存件")
	assert.Contains(t, handlerName(withCache[adminLen-1]), "auditIdentitySetter", "缓存件前应为审计身份注入件")
	assert.Contains(t, handlerName(withCache[adminLen]), "HTTPCacheForGuard", "链尾应为受保护路由 HTTP 缓存件")
	assert.Len(t, UserGuard(), userLen, "仅配置管理端缓存时用户端守卫链长度不变")

	// 对称：用户端缓存启用时用户端守卫链追加缓存件，管理端不变
	global.Config().Server.Admin.Cache = config.HTTPCacheConfig{}
	global.Config().Server.User.Cache = config.HTTPCacheConfig{
		Enabled: true,
		Addr:    mr.Addr(),
		Rules:   []config.HTTPCacheRule{{Path: "/user/account/users"}},
	}
	withUserCache := UserGuard()
	require.Len(t, withUserCache, userLen+1, "启用且含受保护规则时用户端守卫链应追加缓存件")
	assert.Contains(t, handlerName(withUserCache[userLen]), "HTTPCacheForGuard", "用户端链尾应为受保护路由 HTTP 缓存件")
	assert.Len(t, AdminGuard(), adminLen, "仅配置用户端缓存时管理端守卫链长度不变")
	global.Config().Server.User.Cache = config.HTTPCacheConfig{}

	global.Config().Server.Admin.Cache = config.HTTPCacheConfig{
		Enabled: true,
		Addr:    mr.Addr(),
		Rules:   []config.HTTPCacheRule{{Path: "/admin/account/ping", Scope: config.HTTPCacheScopePublic}},
	}
	assert.Len(t, AdminGuard(), adminLen, "只有公开规则时守卫链不应追加缓存件")
}
