package account

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/httpcontext"
	"github.com/gomooth/pkg/http/jwt"
	"github.com/gomooth/pkg/http/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/helper"
	accountmw "server-api/modules/account/internal/middleware"
	sharedaudit "server-api/shared/audit"
)

func setAdminHTTPCache(t *testing.T, cnf config.HTTPCacheConfig) {
	t.Helper()
	orig := global.Config().Server.Admin.Cache
	accountmw.ResetHTTPCacheForTest()
	global.Config().Server.Admin.Cache = cnf
	t.Cleanup(func() {
		global.Config().Server.Admin.Cache = orig
		accountmw.ResetHTTPCacheForTest()
	})
}

func useStatelessGuard(t *testing.T) {
	t.Helper()
	orig := global.Config().App.SessionMode
	global.Config().App.SessionMode = helper.SessionModeStateless
	helper.ResetSessionModeForTest()
	t.Cleanup(func() {
		global.Config().App.SessionMode = orig
		helper.ResetSessionModeForTest()
	})
}

func guardCacheToken(t *testing.T, id uint, face string, ttl time.Duration, roles ...httpcontext.IRole) string {
	t.Helper()
	tk, err := jwt.NewTokenBuilder([]byte(global.Config().App.Secret), httpcontext.User{
		ID:      id,
		Account: fmt.Sprintf("cache-user-%d", id),
		Roles:   roles,
	}).WithExtendData("face", face).WithExpiration(ttl).Build()
	require.NoError(t, err)
	str, err := tk.ToString(context.Background())
	require.NoError(t, err)
	return str
}

func guardCacheGet(t *testing.T, srv *httptest.Server, path, token string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
	require.NoError(t, err)
	if token != "" {
		req.Header.Set(jwt.AuthorizationHeaderKey, jwt.AuthorizationValue(token))
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(body)
}

func TestGuardCacheTailAfterAuth(t *testing.T) {
	useStatelessGuard(t)
	mr := miniredis.RunT(t)
	setAdminHTTPCache(t, config.HTTPCacheConfig{
		Enabled:    true,
		Addr:       mr.Addr(),
		DefaultTTL: 60,
		Rules:      []config.HTTPCacheRule{{Path: "/admin/cache/items/:id"}},
	})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(middleware.HttpContext())

	var identity uint
	router.Use(func(c *gin.Context) {
		c.Next()
		if v, ok := c.Get(sharedaudit.IdentityKey); ok {
			if id, ok := v.(sharedaudit.Identity); ok {
				identity = id.UserID
			}
		}
	})

	runs := map[string]int{}
	router.Group("/admin/cache/items", helper.AdminGuard()...).GET("/:id", func(c *gin.Context) {
		runs["items"]++
		c.String(http.StatusOK, fmt.Sprintf("item:%s:%d", c.Param("id"), runs["items"]))
	})
	router.Group("/admin/cache/other", helper.AdminGuard()...).GET("", func(c *gin.Context) {
		runs["other"]++
		c.String(http.StatusOK, fmt.Sprintf("other:%d", runs["other"]))
	})

	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)

	super := guardCacheToken(t, 1, "admin", time.Hour, attr.RoleUser, attr.RoleSuper)
	plain := guardCacheToken(t, 2, "admin", time.Hour, attr.RoleUser)
	cross := guardCacheToken(t, 3, "user", time.Hour, attr.RoleUser, attr.RoleSuper)

	code, _ := guardCacheGet(t, srv, "/admin/cache/items/7", "")
	assert.Equal(t, http.StatusUnauthorized, code, "无令牌应返回 401")

	code, _ = guardCacheGet(t, srv, "/admin/cache/items/7", plain)
	assert.Equal(t, http.StatusForbidden, code, "无管理角色令牌应返回 403")

	code, _ = guardCacheGet(t, srv, "/admin/cache/items/7", cross)
	assert.Equal(t, http.StatusUnauthorized, code, "跨面令牌应返回 401")

	assert.Empty(t, runs, "未通过鉴权的请求不应到达处理器")
	assert.Empty(t, mr.Keys(), "未通过鉴权的请求不应写入缓存")

	identity = 0
	code1, body1 := guardCacheGet(t, srv, "/admin/cache/items/7", super)
	assert.Equal(t, http.StatusOK, code1)
	assert.Equal(t, uint(1), identity, "首次请求后审计身份应已写入上下文")

	identity = 0
	code2, body2 := guardCacheGet(t, srv, "/admin/cache/items/7", super)
	assert.Equal(t, http.StatusOK, code2)
	assert.Equal(t, body1, body2, "命中缓存应回放相同响应体")
	assert.Equal(t, 1, runs["items"], "命中缓存后处理器只应执行一次")
	assert.Equal(t, uint(1), identity, "命中回放时审计身份应已就绪")

	keys := mr.Keys()
	sort.Strings(keys)
	assert.Equal(t, []string{"httpCache:admin:GET:/admin/cache/items/7::uid=1"}, keys)

	// 缓存热态下复测：无令牌、无管理角色、跨面令牌仍被鉴权拒绝，命中不了缓存
	code, _ = guardCacheGet(t, srv, "/admin/cache/items/7", "")
	assert.Equal(t, http.StatusUnauthorized, code, "缓存就绪后无令牌请求仍应被鉴权拒绝")
	code, _ = guardCacheGet(t, srv, "/admin/cache/items/7", plain)
	assert.Equal(t, http.StatusForbidden, code, "缓存就绪后无管理角色令牌仍应返回 403")
	code, _ = guardCacheGet(t, srv, "/admin/cache/items/7", cross)
	assert.Equal(t, http.StatusUnauthorized, code, "缓存就绪后跨面令牌仍应返回 401")
	assert.Equal(t, 1, runs["items"], "缓存热态下被拒请求不应到达处理器")

	code, _ = guardCacheGet(t, srv, "/admin/cache/other", super)
	assert.Equal(t, http.StatusOK, code)
	code, _ = guardCacheGet(t, srv, "/admin/cache/other", super)
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, 2, runs["other"], "未列入缓存规则的路由每次都应执行处理器")
	assert.Len(t, mr.Keys(), 1, "未列入规则的路由不应写入缓存键")
}

func TestGuardCacheTailExpiredTokenWithinLeeway(t *testing.T) {
	useStatelessGuard(t)
	mr := miniredis.RunT(t)
	setAdminHTTPCache(t, config.HTTPCacheConfig{
		Enabled:    true,
		Addr:       mr.Addr(),
		DefaultTTL: 60,
		Rules:      []config.HTTPCacheRule{{Path: "/admin/cache/leeway"}},
	})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(middleware.HttpContext())

	var hits int
	router.Group("/admin/cache/leeway", helper.AdminGuard()...).GET("", func(c *gin.Context) {
		hits++
		c.String(http.StatusOK, fmt.Sprintf("leeway:%d", hits))
	})

	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)

	token := guardCacheToken(t, 1, "admin", time.Second, attr.RoleUser, attr.RoleSuper)
	time.Sleep(1500 * time.Millisecond)

	code, _ := guardCacheGet(t, srv, "/admin/cache/leeway", token)
	assert.Equal(t, http.StatusOK, code, "令牌过期但仍在守卫宽限内时应正常响应而非 500")
	assert.Equal(t, 1, hits, "处理器应执行一次")
	assert.Len(t, mr.Keys(), 1, "宽限内请求应正常写入缓存键")
}
