package httpserver

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 纯单测档：无 TestMain、不读配置、不碰 storage——Metrics 走 otel 全局
// API（默认 noop meter provider），instrument 零副作用，只需验证口径与
// 透传行为，不断言指标数值。

// TestMetricsRouteLabel route 标签口径：命中路由返回 gin 路由模板
// （FullPath——具体路径不入标签，防高基数）；未匹配路由（404 链）返回
// 常量 "unmatched"（空模板兜底）。
func TestMetricsRouteLabel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Metrics("user"))

	var matched, unmatched *gin.Context
	r.GET("/users/:id", func(c *gin.Context) {
		matched = c
		c.Status(http.StatusOK)
	})
	r.NoRoute(func(c *gin.Context) {
		unmatched = c
		c.Status(http.StatusNotFound)
	})

	doReq := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// 命中路由：/users/42 → 标签取模板 /users/:id 而非具体路径
	w := doReq("/users/42")
	require.Equal(t, http.StatusOK, w.Code)
	require.NotNil(t, matched, "命中路由应捕获 gin.Context")
	assert.Equal(t, "/users/:id", RouteLabel(matched), "命中路由：route 标签应为路由模板（FullPath）")

	// 未匹配路由：走 404 链（全局中间件仍执行），FullPath 为空 → 常量
	w = doReq("/no/such/route")
	require.Equal(t, http.StatusNotFound, w.Code)
	require.NotNil(t, unmatched, "未匹配路由应捕获 gin.Context")
	assert.Equal(t, "unmatched", RouteLabel(unmatched), "未匹配路由：route 标签应回落常量 unmatched")
}

// TestMetricsPassThrough 挂 Metrics 的路由 handler 正常 200：noop
// provider 下打点零副作用——不 panic、不改写状态码与响应体。
func TestMetricsPassThrough(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Metrics("user"))
	r.GET("/ping", func(c *gin.Context) {
		c.String(http.StatusOK, "pong")
	})

	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "pong", w.Body.String())
}
