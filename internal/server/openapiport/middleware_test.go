package openapiport

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFaceMiddlewarePassthroughWhenRedisDisabled 面级件降级直通（Review
// Focus #5）：Redis 全局未启用（纯单测档零装配，_redisClient 为 nil）→
// ipRateLimit/httpCache 返回直通 handler，调用不 panic——clone 开箱
// 零外部依赖语义搬家保持（spec D4）。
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
		})
	}
}
