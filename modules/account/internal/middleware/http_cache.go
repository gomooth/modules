package middleware

import (
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/jwt"
	"github.com/gomooth/pkg/http/middleware"
	"github.com/redis/go-redis/v9"

	"server-api/internal/global"
	"server-api/modules/account/internal/helper"
)

// HTTPCache 按端口构造 HTTP 缓存中间件（缓存 Redis 连接参数由端口运行器传入）。
func HTTPCache(addr, password string, db int) gin.HandlerFunc {
	jwtOpt := helper.JWTOption(false)
	return middleware.HttpCache(
		middleware.WithHttpCacheLogger(global.Log),
		middleware.WithHttpCacheUserIDFunc(func(c *gin.Context) (uint, error) {
			user, err := jwt.ParseJWTUser(c, jwtOpt)
			if err != nil || user == nil {
				return 0, err
			}
			return user.ID, nil
		}),
		middleware.WithHttpCacheGlobalDuration(5*time.Minute),
		middleware.WithHttpCacheRedisStore(redis.NewClient(&redis.Options{
			Addr:     addr,
			Password: password,
			DB:       db,
		})),
		middleware.WithHttpCacheGlobalSkipFields("v"),
		// 路由规则为白名单语义（pkg matchRoute：精确或 route+"/" 前缀命中，
		// rule==nil 即不缓存），原 "/user/" 尾斜杠键永不命中——用户端缓存
		// 特性从未生效（既有缺陷，2026-11-30 核实）。此处移除死行、不激活：
		// 激活需 withToken 用户级缓存键语义设计（含跨用户共享面审查），
		// 留待后续功能迭代。UserIDFunc 保留（withToken 路由的既有接线）。
	)
}
