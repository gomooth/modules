// 面级中间件（限流/请求缓存）——纯平台件组装（零模块依赖），随端口
// setup 装配（原住 account 面壳，归位后先于一切面
// 路由注册挂载，克隆者看 openapiport 单文件即看全端口中间件栈）。
package openapiport

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"
	goredis "github.com/redis/go-redis/v9"
	"github.com/ulule/limiter/v3"
	"github.com/ulule/limiter/v3/drivers/store/redis"

	"server-api/internal/global"
)

const (
	ipLimit = "50-S" // 每个IP每秒50次
)

// ipRateLimit 开放面 IP 限流（面级件）。Redis 未启用时降级为直通
// （clone 开箱零外部依赖； 禁用组件返回 error 的容错）。
func ipRateLimit() gin.HandlerFunc {
	client, err := global.RedisClient()
	if err != nil {
		slog.Warn("openapi rate limiter disabled: redis unavailable", "err", err)
		return func(c *gin.Context) {}
	}
	return ipRateLimitWith(client)
}

// ipRateLimitWith 构造开放面 IP 限流件（客户端注入缝：测试用 miniredis）。
// 带 WithRateLimitFailOpen：store 运行期故障放行 + Warn（限流是软保护，
// 不连坐开放面可用性）。
func ipRateLimitWith(client *goredis.Client) gin.HandlerFunc {
	store, err := redis.NewStoreWithOptions(client, limiter.StoreOptions{
		Prefix: "openapi:limiter:byIp",
	})
	if err != nil {
		panic(fmt.Sprintf("openapi rate limiter store: %v", err))
	}

	rate, err := limiter.NewRateFromFormatted(ipLimit)
	if err != nil {
		panic(err)
	}

	limit := limiter.New(store, rate)

	return middleware.IPRateLimit(limit, middleware.WithRateLimitFailOpen())
}

// httpCache 开放面请求缓存（面级件，App-Id 维度）。Redis 未启用时
// 降级为直通（语义同 ipRateLimit）。
func httpCache() gin.HandlerFunc {
	client, err := global.RedisClient()
	if err != nil {
		slog.Warn("openapi http cache disabled: redis unavailable", "err", err)
		return func(c *gin.Context) {}
	}

	return middleware.HttpCache(
		middleware.WithHttpCacheDebug(!global.Env().IsProd()),
		middleware.WithHttpCacheLogger(global.Log),
		middleware.WithHttpCacheGlobalDuration(15*time.Minute),
		middleware.WithHttpCacheGlobalHeaderKey("App-Id"),
		middleware.WithHttpCacheRedisStore(client),
		middleware.WithHttpCacheGlobalSkipFields("v"),
	)
}
