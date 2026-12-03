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

// TestMountPortMiddlewaresCoversLateRoutes 面级件挂载顺序回归：挂载先于路由注册——后注册的路由也被覆盖。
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

// TestMountPortMiddlewaresEmptyMountsNothing 空注册不 panic 且不挂任何件
// （端口是否有面级件由各模块登记决定，如缓存未启用时用户端端口为零）。
func TestMountPortMiddlewaresEmptyMountsNothing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	require.NotPanics(t, func() { MountPortMiddlewares(r, "test-fw-empty") })
	assert.Empty(t, r.Handlers, "空注册不挂任何面级件")
}
