package adminport

import (
	"context"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/registry"
	"server-api/shared/health/api"
	"server-api/testhelper"
)

// TestAdminPortServesRoutesAndFaceMiddleware 端口运行器形状（装配真链）：
// Runner 起服 → registry 路由挂载（端口探针）可答 → 面级件经
// MountPortMiddlewares 被消费（先于一切面路由）。参照 openapiport
// setup_test 的消费验证形态，adminport 增加真实起停（薄壳端口的全部
// 职责即此组合）。
//
// 端口就绪语义：Runner.Start 同步绑定——历史形态是异步绑定竞窗（Start
// 返回 nil 时监听尚未发生，紧随的探针请求可吃 connection refused，全量
// 并发负载下偶发红，曾误诊为 FreePort 端口抢占）。同步绑定后调用方拿到
// nil 返回即可确定端口已在 accept，竞窗根除。
func TestAdminPortServesRoutesAndFaceMiddleware(t *testing.T) {
	require.NoError(t, testhelper.SetupTest(), "测试配置装载失败")
	t.Cleanup(registry.ResetForTest)

	port := testhelper.FreePort(t)
	saved := config.Current().Server.Admin.Addr
	config.Current().Server.Admin.Addr = fmt.Sprintf("127.0.0.1:%d", port)
	t.Cleanup(func() { config.Current().Server.Admin.Addr = saved })

	var hit int32
	registry.RegisterPortMiddleware(registry.PortAdmin, registry.OrderFeature,
		func() []gin.HandlerFunc {
			return []gin.HandlerFunc{func(c *gin.Context) {
				atomic.AddInt32(&hit, 1)
				c.Next()
			}}
		})

	// 端口级路由（cmd 装配层同款登记：健康探针）
	registry.RegisterRoutes(registry.PortAdmin, api.Register)

	app := New(context.Background())
	require.NoError(t, app.Start(context.Background()))
	t.Cleanup(func() { _ = app.Shutdown(context.Background()) })

	// liveness 探针（/ping 恒 200；/readyz 在无 DB 的轻档配置下正确答 503，
	// 不宜作可达断言）
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/ping", port))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode, "端口探针 /ping 应可答（registry 路由挂载真链）")
	assert.Positive(t, atomic.LoadInt32(&hit), "面级件应随端口装配消费（先于路由生效）")
}
