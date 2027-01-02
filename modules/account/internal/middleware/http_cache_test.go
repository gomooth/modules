package middleware

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	pkgmw "github.com/gomooth/pkg/http/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
)

func newCacheTestRedis(t *testing.T) *miniredis.Miniredis {
	t.Helper()
	ResetHTTPCacheForTest()
	mr := miniredis.RunT(t)
	t.Cleanup(ResetHTTPCacheForTest)
	return mr
}

func enabledCacheConfig(addr string, rules ...config.HTTPCacheRule) config.HTTPCacheConfig {
	return config.HTTPCacheConfig{
		Enabled:    true,
		Addr:       addr,
		DefaultTTL: 60,
		Rules:      rules,
	}
}

func staticUserID(id uint) func(*gin.Context) (uint, error) {
	return func(*gin.Context) (uint, error) { return id, nil }
}

func boolPtr(b bool) *bool { return &b }

func cacheKeys(t *testing.T, mr *miniredis.Miniredis) []string {
	t.Helper()
	keys := mr.Keys()
	sort.Strings(keys)
	return keys
}

func cacheEngine(t *testing.T, cache gin.HandlerFunc) (*gin.Engine, map[string]int) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(pkgmw.HttpContext(), cache)

	runs := map[string]int{}
	r.GET("/items/:id", func(c *gin.Context) {
		runs["items"]++
		c.String(http.StatusOK, fmt.Sprintf("item:%s:%d", c.Param("id"), runs["items"]))
	})
	r.GET("/others/:id", func(c *gin.Context) {
		runs["others"]++
		c.String(http.StatusOK, fmt.Sprintf("other:%s:%d", c.Param("id"), runs["others"]))
	})
	return r, runs
}

func get(r *gin.Engine, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestHTTPCacheForGuardMountGate(t *testing.T) {
	mr := newCacheTestRedis(t)

	_, ok := HTTPCacheForGuard("user", config.HTTPCacheConfig{
		Enabled: false,
		Addr:    mr.Addr(),
		Rules:   []config.HTTPCacheRule{{Path: "/items/:id"}},
	}, staticUserID(1))
	assert.False(t, ok, "未启用时不应挂载")

	_, ok = HTTPCacheForGuard("user", enabledCacheConfig(mr.Addr()), staticUserID(1))
	assert.False(t, ok, "启用但无规则时不应挂载")

	_, ok = HTTPCacheForGuard("user", enabledCacheConfig(mr.Addr(),
		config.HTTPCacheRule{Path: "/public", Scope: config.HTTPCacheScopePublic},
	), staticUserID(1))
	assert.False(t, ok, "只有公开规则时不应挂载受保护路由缓存件")

	mw, ok := HTTPCacheForGuard("user", enabledCacheConfig(mr.Addr(),
		config.HTTPCacheRule{Path: "/public", Scope: config.HTTPCacheScopePublic},
		config.HTTPCacheRule{Path: "/items/:id"},
	), staticUserID(1))
	assert.True(t, ok, "含受保护规则时应挂载")
	assert.NotNil(t, mw)
}

func TestMatchRouteRule(t *testing.T) {
	rules := []config.HTTPCacheRule{
		{Path: "/users"},
		{Path: "/users/:id/roles", TTL: 9},
	}

	cases := []struct {
		fullPath string
		wantPath string
		wantOK   bool
	}{
		{"/users", "/users", true},
		{"/users/:id", "/users", true},
		{"/users/:id/roles", "/users/:id/roles", true},
		{"/users2", "", false},
		{"/other", "", false},
		{"", "", false},
	}

	for _, tc := range cases {
		rule, ok := matchRouteRule(rules, tc.fullPath)
		assert.Equal(t, tc.wantOK, ok, "fullPath=%q", tc.fullPath)
		assert.Equal(t, tc.wantPath, rule.Path, "fullPath=%q", tc.fullPath)
	}
}

func TestHTTPCacheForGuardCachesListedRoutesOnly(t *testing.T) {
	mr := newCacheTestRedis(t)
	mw, ok := HTTPCacheForGuard("user", enabledCacheConfig(mr.Addr(),
		config.HTTPCacheRule{Path: "/items/:id"},
	), staticUserID(5))
	require.True(t, ok)

	r, runs := cacheEngine(t, mw)

	w1 := get(r, "/items/7")
	w2 := get(r, "/items/7")
	assert.Equal(t, http.StatusOK, w1.Code)
	assert.Equal(t, http.StatusOK, w2.Code)
	assert.Equal(t, w1.Body.String(), w2.Body.String())
	assert.Equal(t, 1, runs["items"])

	w3 := get(r, "/others/7")
	w4 := get(r, "/others/7")
	assert.Equal(t, http.StatusOK, w3.Code)
	assert.Equal(t, http.StatusOK, w4.Code)
	assert.Equal(t, 2, runs["others"])

	assert.Equal(t, []string{"httpCache:user:GET:/items/7::uid=5"}, cacheKeys(t, mr))
}

func TestHTTPCacheForGuardLastMatchingRuleWins(t *testing.T) {
	mr := newCacheTestRedis(t)
	shared := config.HTTPCacheRule{Path: "/x", ByUser: boolPtr(false)}
	perUser := config.HTTPCacheRule{Path: "/x"}

	runOrder := func(rules ...config.HTTPCacheRule) []string {
		mw, ok := HTTPCacheForGuard("user", enabledCacheConfig(mr.Addr(), rules...), staticUserID(5))
		require.True(t, ok)
		gin.SetMode(gin.TestMode)
		r := gin.New()
		r.Use(pkgmw.HttpContext(), mw)
		r.GET("/x", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
		w := get(r, "/x")
		require.Equal(t, http.StatusOK, w.Code)
		return cacheKeys(t, mr)
	}

	assert.Equal(t, []string{"httpCache:user:GET:/x::uid=5"}, runOrder(shared, perUser))
	mr.FlushDB()
	assert.Equal(t, []string{"httpCache:user:GET:/x:"}, runOrder(perUser, shared))
}

func TestHTTPCacheForGuardSharedAcrossUsers(t *testing.T) {
	mr := newCacheTestRedis(t)
	// 用户身份回调按请求序号递增：1、2 两个用户各请求一次，按用户分键的缓存不会命中
	uid := 0
	mw, ok := HTTPCacheForGuard("admin", enabledCacheConfig(mr.Addr(),
		config.HTTPCacheRule{Path: "/items/:id", ByUser: boolPtr(false)},
	), func(*gin.Context) (uint, error) {
		uid++
		return uint(uid), nil
	})
	require.True(t, ok)

	r, runs := cacheEngine(t, mw)
	w1 := get(r, "/items/7")
	w2 := get(r, "/items/7")
	assert.Equal(t, http.StatusOK, w1.Code)
	assert.Equal(t, http.StatusOK, w2.Code)
	assert.Equal(t, 2, uid, "构造自证：两次请求取到不同的用户身份")
	assert.Equal(t, 1, runs["items"], "不同用户应命中同一份缓存")
	assert.Equal(t, w1.Body.String(), w2.Body.String())
	assert.Equal(t, []string{"httpCache:admin:GET:/items/7:"}, cacheKeys(t, mr))
}

func TestHTTPCacheForGuardSkipsWithoutIdentity(t *testing.T) {
	mr := newCacheTestRedis(t)
	mw, ok := HTTPCacheForGuard("user", enabledCacheConfig(mr.Addr(),
		config.HTTPCacheRule{Path: "/items/:id"},
	), staticUserID(0))
	require.True(t, ok)

	r, runs := cacheEngine(t, mw)
	w1 := get(r, "/items/7")
	w2 := get(r, "/items/7")
	assert.Equal(t, http.StatusOK, w1.Code)
	assert.Equal(t, http.StatusOK, w2.Code)
	assert.Equal(t, 2, runs["items"])
	assert.Empty(t, cacheKeys(t, mr))
}

func TestHTTPCacheForGuardSkipsConfiguredQueryFields(t *testing.T) {
	mr := newCacheTestRedis(t)
	mw, ok := HTTPCacheForGuard("admin", enabledCacheConfig(mr.Addr(),
		config.HTTPCacheRule{Path: "/items/:id", SkipQuery: []string{"_t"}},
	), staticUserID(5))
	require.True(t, ok)

	r, runs := cacheEngine(t, mw)
	require.Equal(t, http.StatusOK, get(r, "/items/7?_t=1&lang=zh").Code)
	require.Equal(t, http.StatusOK, get(r, "/items/7?_t=2&lang=zh").Code)
	assert.Equal(t, 1, runs["items"])

	require.Equal(t, http.StatusOK, get(r, "/items/7?_t=1&lang=en").Code)
	assert.Equal(t, 2, runs["items"])

	assert.Equal(t, []string{
		"httpCache:admin:GET:/items/7:lang=en:uid=5",
		"httpCache:admin:GET:/items/7:lang=zh:uid=5",
	}, cacheKeys(t, mr))
}

func TestHTTPCacheForGuardTTL(t *testing.T) {
	mr := newCacheTestRedis(t)

	mw1, ok := HTTPCacheForGuard("user", enabledCacheConfig(mr.Addr(),
		config.HTTPCacheRule{Path: "/a", TTL: 5},
		config.HTTPCacheRule{Path: "/b"},
	), staticUserID(1))
	require.True(t, ok)

	gin.SetMode(gin.TestMode)
	r1 := gin.New()
	r1.Use(pkgmw.HttpContext(), mw1)
	r1.GET("/a", func(c *gin.Context) { c.String(http.StatusOK, "a") })
	r1.GET("/b", func(c *gin.Context) { c.String(http.StatusOK, "b") })

	require.Equal(t, http.StatusOK, get(r1, "/a").Code)
	require.Equal(t, http.StatusOK, get(r1, "/b").Code)

	ttlA := mr.TTL("httpCache:user:GET:/a::uid=1")
	assert.Greater(t, ttlA, 4*time.Second)
	assert.LessOrEqual(t, ttlA, 5*time.Second)

	ttlB := mr.TTL("httpCache:user:GET:/b::uid=1")
	assert.Greater(t, ttlB, 59*time.Second)
	assert.LessOrEqual(t, ttlB, 60*time.Second)

	mw2, ok := HTTPCacheForGuard("user", config.HTTPCacheConfig{
		Enabled:    true,
		Addr:       mr.Addr(),
		DefaultTTL: 0,
		Rules:      []config.HTTPCacheRule{{Path: "/c"}},
	}, staticUserID(1))
	require.True(t, ok)

	r2 := gin.New()
	r2.Use(pkgmw.HttpContext(), mw2)
	r2.GET("/c", func(c *gin.Context) { c.String(http.StatusOK, "c") })

	require.Equal(t, http.StatusOK, get(r2, "/c").Code)

	ttlC := mr.TTL("httpCache:user:GET:/c::uid=1")
	assert.Greater(t, ttlC, 299*time.Second)
	assert.LessOrEqual(t, ttlC, 300*time.Second)
}

// TestHTTPCacheDefaultTTLExplicit default_ttl 未配置（0，含负值）时缺省时长
// 显式传入中间件（集中缺省 300 秒，不再依赖 pkg 内建缺省）：缓存条目 TTL
// 应为 300 秒。
func TestHTTPCacheDefaultTTLExplicit(t *testing.T) {
	mr := newCacheTestRedis(t)

	for _, defaultTTL := range []int{0, -5} {
		mw, ok := HTTPCacheForGuard("user", config.HTTPCacheConfig{
			Enabled:    true,
			Addr:       mr.Addr(),
			DefaultTTL: defaultTTL,
			Rules:      []config.HTTPCacheRule{{Path: "/items/:id"}},
		}, staticUserID(1))
		require.True(t, ok)

		r, runs := cacheEngine(t, mw)
		require.Equal(t, http.StatusOK, get(r, "/items/7").Code)
		assert.Equal(t, 1, runs["items"], "default_ttl=%d", defaultTTL)

		ttl := mr.TTL("httpCache:user:GET:/items/7::uid=1")
		assert.Greater(t, ttl, 299*time.Second, "default_ttl=%d 未配置应取集中缺省 300 秒", defaultTTL)
		assert.LessOrEqual(t, ttl, 300*time.Second, "default_ttl=%d", defaultTTL)

		mr.FlushDB()
		ResetHTTPCacheForTest()
	}
}

func TestHTTPCacheClientSharedPerPort(t *testing.T) {
	mr := newCacheTestRedis(t)
	cnf := enabledCacheConfig(mr.Addr())

	u1 := httpCacheClient("user", cnf)
	u2 := httpCacheClient("user", cnf)
	assert.Same(t, u1, u2)

	a1 := httpCacheClient("admin", cnf)
	assert.NotSame(t, u1, a1)

	ResetHTTPCacheForTest()
	u3 := httpCacheClient("user", cnf)
	assert.NotSame(t, u1, u3)
}

// TestCloseHTTPCache CloseHTTPCache 关闭并清空全部端口的缓存 Redis 客户端：
// 关闭后客户端不可用、表为空；再次取客户端得到新实例；重复关闭不报错。
func TestCloseHTTPCache(t *testing.T) {
	mr := newCacheTestRedis(t)
	cnf := enabledCacheConfig(mr.Addr())

	u := httpCacheClient("user", cnf)
	a := httpCacheClient("admin", cnf)
	_, err := u.Ping(context.Background()).Result()
	require.NoError(t, err, "构造自证：关闭前客户端可用")

	require.NoError(t, CloseHTTPCache())

	assert.Zero(t, HTTPCacheClientCountForTest(), "关闭后不应残留客户端")
	publicRuleWarned.Store("user /x", true)
	ResetHTTPCacheForTest()
	_, warned := publicRuleWarned.Load("user /x")
	assert.False(t, warned, "测试复位应连带清空误配告警记录")
	_, err = u.Ping(context.Background()).Result()
	assert.Error(t, err, "关闭后原客户端应不可用")
	_, err = a.Ping(context.Background()).Result()
	assert.Error(t, err, "关闭后原客户端应不可用")

	assert.NoError(t, CloseHTTPCache(), "无客户端时关闭应成功")

	u2 := httpCacheClient("user", cnf)
	assert.NotSame(t, u, u2, "关闭后再取应得到新客户端")
	_, err = u2.Ping(context.Background()).Result()
	assert.NoError(t, err, "新客户端应可用")
}

func TestWithoutUserDimensionKeepsOriginal(t *testing.T) {
	enabled := true
	rules := []config.HTTPCacheRule{
		{Path: "/a", ByUser: &enabled},
		{Path: "/b", ByUser: boolPtr(false)},
		{Path: "/c"},
	}

	out := withoutUserDimension(rules)

	require.Len(t, out, 3)
	for i := range out {
		require.NotNil(t, out[i].ByUser, "out[%d].ByUser 应为显式指针", i)
		assert.False(t, *out[i].ByUser, "out[%d].ByUser 应置为 false", i)
	}
	// 原切片与其元素不被改写
	assert.True(t, *rules[0].ByUser, "原规则的 ByUser=true 不应被改写")
	assert.False(t, *rules[1].ByUser, "原规则的 ByUser=false 不应被改写")
	assert.Nil(t, rules[2].ByUser, "原规则未显式声明的 ByUser 不应被改写")
	assert.NotSame(t, rules[0].ByUser, out[0].ByUser, "应为新指针而非复用原指针")
}

// TestHTTPCacheForOpenAPIPassThrough 开放面缓存件的直通分支：非 GET、appID
// 回调返回 false（无已验签应用）时不进缓存，处理器照常执行、不写缓存键。
func TestHTTPCacheForOpenAPIPassThrough(t *testing.T) {
	mr := newCacheTestRedis(t)

	t.Run("appID 返回 false 时不进缓存", func(t *testing.T) {
		mw, ok := HTTPCacheForOpenAPI(enabledCacheConfig(mr.Addr(), config.HTTPCacheRule{Path: "/x"}), authedAppID)
		require.True(t, ok)
		r, runs, _ := openAPICacheEngineWith(t, mw)
		require.Equal(t, http.StatusOK, openAPICacheGet(r, "").Code)
		require.Equal(t, http.StatusOK, openAPICacheGet(r, "").Code)
		assert.Equal(t, 2, *runs)
		assert.Empty(t, cacheKeys(t, mr))
	})

	t.Run("非 GET 时不进缓存", func(t *testing.T) {
		mw, ok := HTTPCacheForOpenAPI(enabledCacheConfig(mr.Addr(), config.HTTPCacheRule{Path: "/x"}), authedAppID)
		require.True(t, ok)
		gin.SetMode(gin.TestMode)
		r := gin.New()
		r.Use(pkgmw.HttpContext(), mw)
		runs := 0
		r.POST("/x", func(c *gin.Context) {
			runs++
			c.String(http.StatusOK, "posted")
		})
		post := func() *httptest.ResponseRecorder {
			req := httptest.NewRequest(http.MethodPost, "/x", nil)
			req.Header.Set("X-Auth-App", "acme")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			return w
		}
		require.Equal(t, http.StatusOK, post().Code)
		require.Equal(t, http.StatusOK, post().Code)
		assert.Equal(t, 2, runs)
		assert.Empty(t, cacheKeys(t, mr))
	})
}

// openAPICacheEngineWith 以给定的缓存件组装开放面探针引擎（计数器与所见应用头）。
func openAPICacheEngineWith(t *testing.T, mw gin.HandlerFunc) (*gin.Engine, *int, *string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(pkgmw.HttpContext(), mw)

	runs := 0
	var seenAppID string
	r.GET("/x", func(c *gin.Context) {
		runs++
		seenAppID = c.GetHeader("App-Id")
		c.String(http.StatusOK, "first="+c.GetHeader("X-Auth-App"))
	})
	return r, &runs, &seenAppID
}

func publicCacheEngine(t *testing.T, cache gin.HandlerFunc) (*gin.Engine, *int) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(pkgmw.HttpContext(), cache)

	runs := 0
	guard := func(c *gin.Context) {
		if c.GetHeader("X-Cred") == "" {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		c.Next()
	}
	r.GET("/admin/x", ProtectedRouteMark, guard, func(c *gin.Context) {
		runs++
		c.String(http.StatusOK, fmt.Sprintf("admin-x:%d", runs))
	})
	return r, &runs
}

func do(r *gin.Engine, path, cred string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if cred != "" {
		req.Header.Set("X-Cred", cred)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestHTTPCacheForPublicMountGate(t *testing.T) {
	mr := newCacheTestRedis(t)

	_, ok := HTTPCacheForPublic("user", config.HTTPCacheConfig{
		Enabled: false,
		Addr:    mr.Addr(),
		Rules:   []config.HTTPCacheRule{{Path: "/x", Scope: config.HTTPCacheScopePublic}},
	})
	assert.False(t, ok, "未启用时不应挂载")

	_, ok = HTTPCacheForPublic("user", enabledCacheConfig(mr.Addr()))
	assert.False(t, ok, "启用但无规则时不应挂载")

	_, ok = HTTPCacheForPublic("user", enabledCacheConfig(mr.Addr(),
		config.HTTPCacheRule{Path: "/items/:id"},
	))
	assert.False(t, ok, "只有受保护规则时不应挂载公开缓存件")

	mw, ok := HTTPCacheForPublic("user", enabledCacheConfig(mr.Addr(),
		config.HTTPCacheRule{Path: "/items/:id"},
		config.HTTPCacheRule{Path: "/x", Scope: config.HTTPCacheScopePublic},
	))
	assert.True(t, ok, "含公开规则时应挂载")
	assert.NotNil(t, mw)
}

func TestHTTPCacheForPublicCachesAnonymousGet(t *testing.T) {
	mr := newCacheTestRedis(t)
	rule := config.HTTPCacheRule{Path: "/x", Scope: config.HTTPCacheScopePublic}
	mw, ok := HTTPCacheForPublic("user", enabledCacheConfig(mr.Addr(), rule))
	require.True(t, ok)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(pkgmw.HttpContext(), mw)

	runs := 0
	r.GET("/x", func(c *gin.Context) {
		runs++
		c.String(http.StatusOK, fmt.Sprintf("public:%d", runs))
	})

	w1 := get(r, "/x")
	w2 := get(r, "/x")
	assert.Equal(t, http.StatusOK, w1.Code)
	assert.Equal(t, http.StatusOK, w2.Code)
	assert.Equal(t, w1.Body.String(), w2.Body.String())
	assert.Equal(t, 1, runs)
	assert.Equal(t, []string{"httpCache:user:GET:/x:"}, cacheKeys(t, mr))
}

func TestHTTPCacheForPublicSkipsProtectedRoutes(t *testing.T) {
	mr := newCacheTestRedis(t)
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(prevLogger) })

	mw, ok := HTTPCacheForPublic("admin", enabledCacheConfig(mr.Addr(),
		config.HTTPCacheRule{Path: "/admin/x", Scope: config.HTTPCacheScopePublic},
	))
	require.True(t, ok)

	r, runs := publicCacheEngine(t, mw)

	w1 := do(r, "/admin/x", "yes")
	assert.Equal(t, http.StatusOK, w1.Code)
	assert.Equal(t, 1, *runs)
	assert.Empty(t, cacheKeys(t, mr))

	w2 := do(r, "/admin/x", "")
	assert.Equal(t, http.StatusUnauthorized, w2.Code)
	assert.Equal(t, 1, *runs)
}

func TestHTTPCacheForPublicWarnsOnceOnMisconfiguredRule(t *testing.T) {
	mr := newCacheTestRedis(t)
	mw, ok := HTTPCacheForPublic("admin", enabledCacheConfig(mr.Addr(),
		config.HTTPCacheRule{Path: "/admin/x", Scope: config.HTTPCacheScopePublic},
	))
	require.True(t, ok)

	r, _ := publicCacheEngine(t, mw)
	r.GET("/admin/y", ProtectedRouteMark, func(c *gin.Context) {
		c.String(http.StatusOK, "admin-y")
	})

	var buf bytes.Buffer
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prevLogger) })

	require.Equal(t, http.StatusOK, do(r, "/admin/x", "yes").Code)
	require.Equal(t, http.StatusOK, do(r, "/admin/x", "yes").Code)
	require.Equal(t, http.StatusOK, do(r, "/admin/y", "yes").Code)

	out := buf.String()
	assert.Equal(t, 1, strings.Count(out, "http cache: public rule matches a protected route, rule has no effect"))
	assert.Contains(t, out, "route=/admin/x")
	assert.NotContains(t, out, "route=/admin/y")
}

func authedAppID(c *gin.Context) (string, bool) {
	id := c.GetHeader("X-Auth-App")
	if id == "" {
		return "", false
	}
	return id, true
}

func openAPICacheEngine(
	t *testing.T,
	mr *miniredis.Miniredis,
	rules ...config.HTTPCacheRule,
) (*gin.Engine, *int, *string) {
	t.Helper()
	mw, ok := HTTPCacheForOpenAPI(enabledCacheConfig(mr.Addr(), rules...), authedAppID)
	require.True(t, ok)
	return openAPICacheEngineWith(t, mw)
}

func openAPICacheGet(r *gin.Engine, app string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set("App-Id", "forged")
	if app != "" {
		req.Header.Set("X-Auth-App", app)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestHTTPCacheForOpenAPIPerApp(t *testing.T) {
	mr := newCacheTestRedis(t)
	r, runs, seenAppID := openAPICacheEngine(t, mr, config.HTTPCacheRule{Path: "/x"})

	w1 := openAPICacheGet(r, "acme")
	assert.Equal(t, http.StatusOK, w1.Code)
	assert.Equal(t, "first=acme", w1.Body.String())
	assert.Equal(t, "acme", *seenAppID, "处理器看到的 App-Id 头应被上下文身份覆盖")
	assert.Equal(t, 1, *runs)

	w2 := openAPICacheGet(r, "acme")
	assert.Equal(t, http.StatusOK, w2.Code)
	assert.Equal(t, "first=acme", w2.Body.String())
	assert.Equal(t, 1, *runs)

	w3 := openAPICacheGet(r, "other")
	assert.Equal(t, http.StatusOK, w3.Code)
	assert.Equal(t, "first=other", w3.Body.String())
	assert.Equal(t, "other", *seenAppID)
	assert.Equal(t, 2, *runs)

	assert.Equal(t, []string{
		"httpCache:openapi:GET:/x:app-id=acme",
		"httpCache:openapi:GET:/x:app-id=other",
	}, cacheKeys(t, mr))
}
