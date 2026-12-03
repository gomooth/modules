package openapiport

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFaceMiddlewarePassthroughWhenRedisDisabled 面级件降级直通：
// Redis 全局未启用（纯单测档零装配，_redisClient 为 nil）→
// ipRateLimit/httpCache 返回直通 handler，调用不 panic 且不中断请求
// （直通放行语义——限流/缓存在无 Redis 环境不拦请求）——clone 开箱
// 零外部依赖语义搬家保持。
func TestFaceMiddlewarePassthroughWhenRedisDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for name, factory := range map[string]func() gin.HandlerFunc{
		"ipRateLimit": ipRateLimit,
		"httpCache":   httpCache,
	} {
		t.Run(name, func(t *testing.T) {
			handler := factory()
			require.NotNil(t, handler)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			assert.NotPanics(t, func() { handler(c) })
			assert.False(t, c.IsAborted(), "Redis 未启用时面级件应直通放行（不中断请求）")
		})
	}
}

// TestIPRateLimitStoreErrFailOpen Redis 运行期故障：限流件放行不 500
// （WithRateLimitFailOpen 生效——限流是软保护，不连坐开放面可用性）。
func TestIPRateLimitStoreErrFailOpen(t *testing.T) {
	gin.SetMode(gin.TestMode)

	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	handler := ipRateLimitWith(client)
	require.NotNil(t, handler)

	mr.Close()

	r := gin.New()
	r.Use(handler)
	r.GET("/test", func(c *gin.Context) { c.String(http.StatusOK, "ok") })

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/test", nil))
	assert.Equal(t, http.StatusOK, w.Code, "Redis 故障期应放行（fail-open）而非 500")
}
