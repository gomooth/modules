package httpserver

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/registry"
)

// TestMountPortMiddlewaresCoversLateRoutes 面级件挂载顺序回归（Review
// Focus #3 / B 波 spec D4）：挂载先于路由注册——后注册的路由也被覆盖。
// gin Use 只对后续路由生效、面挂载序 = modules.go 清单序（mooth 字母序）
// 不可依赖——字母序先于 account 的模块面曾静默丢端口缓存。
func TestMountPortMiddlewaresCoversLateRoutes(t *testing.T) {
	registry.RegisterPortMiddleware("test-fw-order", registry.OrderFeature, func() []gin.HandlerFunc {
		return []gin.HandlerFunc{func(c *gin.Context) { c.Set("fw-hit", true) }}
	})

	gin.SetMode(gin.TestMode)
	r := gin.New()
	MountPortMiddlewares(r, "test-fw-order") // 挂载在路由注册之前

	served := false
	r.GET("/late", func(c *gin.Context) {
		v, _ := c.Get("fw-hit")
		served = v == true
	})

	req := httptest.NewRequest(http.MethodGet, "/late", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.True(t, served, "后注册路由应被面级件覆盖（顺序即覆盖面）")
}

// TestMountPortMiddlewaresPanicWhenEmpty 空注册 fail-fast：
// account 为面级件唯一注册者（模板标配），端口取不到注册件 = 装配异常，
// 启动期 panic 报错（rate_limiter panic 先例）——绝不静默裸奔。
func TestMountPortMiddlewaresPanicWhenEmpty(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	assert.PanicsWithValue(t,
		"面级中间件未注册（端口 test-fw-empty）：account 模块未装配？检查 modules/modules.go 清单",
		func() { MountPortMiddlewares(r, "test-fw-empty") },
	)
}
