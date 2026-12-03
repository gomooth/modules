package httpserver

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/testhelper"
)

// CORS 生产白名单行为测试。响应头断言一律走
// httptest.NewServer 真实请求（Recorder 不冻结头图，验证不了
// 「客户端实际收到什么」——testing-standard「真实 HTTP 可达性验证」）。
//
// 「跨域被拒」断言口径 = Access-Control-Allow-Origin 头缺失：
// gin-contrib/cors 对不允许的 origin 不回写 ACAO，请求本身可能被
// 403 中断也可能继续执行（浏览器侧拦截兜底）——不对状态码下断言，
// 只对头可达性下断言。

const (
	corsTestAllowedOrigin = "https://ok.example.com"
	corsTestEvilOrigin    = "https://evil.com"
)

// setupCORSBootTest 轻档初始化 + 内存态改 env 与 user 端口 CORS origins。
// config.Current() 返回可变指针，泄漏会污染同进程其他用例——复位挂
// t.Cleanup（testing-standard 全局态清理纪律）。
func setupCORSBootTest(t *testing.T, env string, origins []string) {
	t.Helper()

	require.NoError(t, testhelper.SetupTest(), "SetupTest 应成功")

	savedEnv := config.Current().App.Env
	savedOrigins := config.Current().Server.User.CORS.Origins
	t.Cleanup(func() {
		config.Current().App.Env = savedEnv
		config.Current().Server.User.CORS.Origins = savedOrigins
	})

	config.Current().App.Env = env
	config.Current().Server.User.CORS.Origins = origins
}

// newCORSTestEngine 构造挂 CORS("user") 的测试引擎 + /probe 路由
// （浏览器预检 OPTIONS 打在实际请求路径上，不单独注册 OPTIONS 路由——
// 与端口引擎生产行为一致，由 CORS 中间件应答）。
func newCORSTestEngine() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(CORS("user"))
	r.GET("/probe", func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})
	return r
}

// doCORSRequest 发真实 HTTP 请求（origin 为空 = 不带 Origin 头）。
func doCORSRequest(t *testing.T, r *gin.Engine, method, origin string) *http.Response {
	t.Helper()

	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	req, err := http.NewRequest(method, srv.URL+"/probe", nil)
	require.NoError(t, err, "构造请求应成功")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err, "真实 HTTP 请求应成功")
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// TestCORSModes prod 白名单三态：白名单内 origin 的预检回写 ACAO；
// 名单外 origin 无 ACAO（跨域被拒）；origins 未配置 = fail-secure
// 全拒（任何 origin 均无 ACAO）。
func TestCORSModes(t *testing.T) {
	t.Run("prod 白名单内 origin 预检回写 ACAO", func(t *testing.T) {
		setupCORSBootTest(t, "prod", []string{corsTestAllowedOrigin})

		resp := doCORSRequest(t, newCORSTestEngine(), http.MethodOptions, corsTestAllowedOrigin)
		assert.Equal(t, corsTestAllowedOrigin, resp.Header.Get("Access-Control-Allow-Origin"),
			"白名单内 origin 的 OPTIONS 预检应回写 ACAO")
	})

	t.Run("prod 名单外 origin 无 ACAO", func(t *testing.T) {
		setupCORSBootTest(t, "prod", []string{corsTestAllowedOrigin})

		resp := doCORSRequest(t, newCORSTestEngine(), http.MethodGet, corsTestEvilOrigin)
		assert.Empty(t, resp.Header.Get("Access-Control-Allow-Origin"),
			"名单外 origin 的请求不应带 ACAO（跨域被拒，浏览器侧拦截）")
	})

	t.Run("prod 未配置 origins 拒绝所有跨域", func(t *testing.T) {
		setupCORSBootTest(t, "prod", nil)

		resp := doCORSRequest(t, newCORSTestEngine(), http.MethodGet, corsTestEvilOrigin)
		assert.Empty(t, resp.Header.Get("Access-Control-Allow-Origin"),
			"prod 空 origins 应 fail-secure：任何 origin 均无 ACAO")
	})
}

// TestCORSPassesNoOriginRequests 无 Origin 头（非 CORS 请求）不受白名单
// 影响：即使 prod fail-secure（空名单），普通请求仍 200 到达 handler。
func TestCORSPassesNoOriginRequests(t *testing.T) {
	t.Run("prod 已配置白名单", func(t *testing.T) {
		setupCORSBootTest(t, "prod", []string{corsTestAllowedOrigin})

		resp := doCORSRequest(t, newCORSTestEngine(), http.MethodGet, "")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "无 Origin 头的请求应正常到达 handler")
		assert.Empty(t, resp.Header.Get("Access-Control-Allow-Origin"), "非 CORS 请求不应带 ACAO")
	})

	t.Run("prod 空名单（fail-secure 极端态）", func(t *testing.T) {
		setupCORSBootTest(t, "prod", nil)

		resp := doCORSRequest(t, newCORSTestEngine(), http.MethodGet, "")
		assert.Equal(t, http.StatusOK, resp.StatusCode, "fail-secure 也不应拦截非 CORS 请求")
		assert.Empty(t, resp.Header.Get("Access-Control-Allow-Origin"), "非 CORS 请求不应带 ACAO")
	})
}

// TestCORSNonProdAllowsAll 非生产环境全放行：任意 origin（含名单外）
// 响应均回写 ACAO。
func TestCORSNonProdAllowsAll(t *testing.T) {
	setupCORSBootTest(t, "local", nil)

	resp := doCORSRequest(t, newCORSTestEngine(), http.MethodGet, corsTestEvilOrigin)
	assert.Equal(t, corsTestEvilOrigin, resp.Header.Get("Access-Control-Allow-Origin"),
		"非 prod 环境应全放行：任意 origin 回写 ACAO")
}

// TestCORSUnrecognizedEnvRejectsCrossOrigin 环境标识未识别的取值（拼错、
// 未配置）按生产形态处理：名单外 origin 不回写 ACAO，名单内 origin 照常回写。
func TestCORSUnrecognizedEnvRejectsCrossOrigin(t *testing.T) {
	for _, env := range []string{"dev", ""} {
		t.Run(fmt.Sprintf("env=%q", env), func(t *testing.T) {
			setupCORSBootTest(t, env, []string{corsTestAllowedOrigin})

			resp := doCORSRequest(t, newCORSTestEngine(), http.MethodGet, corsTestEvilOrigin)
			assert.Empty(t, resp.Header.Get("Access-Control-Allow-Origin"),
				"未识别取值应按生产形态处理：名单外 origin 不回写 ACAO")

			resp = doCORSRequest(t, newCORSTestEngine(), http.MethodOptions, corsTestAllowedOrigin)
			assert.Equal(t, corsTestAllowedOrigin, resp.Header.Get("Access-Control-Allow-Origin"),
				"名单内 origin 照常回写 ACAO")
		})
	}
}

// TestOriginMatcherCacheBounded 缓存容量有界（满则全清重建）：机制保证
// 而非依赖配置变体数量——热更反复换 origins 不会无界增长。
func TestOriginMatcherCacheBounded(t *testing.T) {
	for i := 0; i < originMatcherCacheCap+8; i++ {
		cachedOriginMatcher([]string{fmt.Sprintf("o%d.example.com", i)})
	}

	originMatcherMu.RLock()
	size := len(originMatcherCache)
	originMatcherMu.RUnlock()
	assert.LessOrEqual(t, size, originMatcherCacheCap, "缓存条目应有界（满则全清重建）")
}
