package httpserver

import (
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"

	"server-api/internal/config"
	"server-api/internal/global"
)

// CORS 端口跨域中间件（spec 裁定 #1）：
//   - 非 prod：全放行
//   - prod 且 origin 为空（无 Origin 头，非 CORS 请求）：放行，不受白名单影响
//   - prod 且 origins 未配置：fail-secure 拒绝所有跨域（构造时 warn 一条）
//   - prod 且 origins 非空：OriginMatcher 白名单匹配，每请求经
//     config.Current() 读取（支持热重载）
//
// port ∈ "user"/"admin"（"openapi" 机器面不走 Setup 链）。
func CORS(port string) gin.HandlerFunc {
	if global.Env().IsProd() && len(portCORSOrigins(port)) == 0 {
		slog.Warn("prod cors origins not configured, cross-origin requests will be rejected", "port", port)
	}

	return middleware.CORS(
		middleware.WithCORSAllowOriginFunc(func(origin string) bool {
			// 无 Origin 头（非 CORS 请求）不受白名单影响
			if origin == "" {
				return true
			}

			// 非生产环境全放行
			if !global.Env().IsProd() {
				return true
			}

			// 生产环境白名单匹配（每请求读当前配置，可热更）
			return config.OriginMatcher(portCORSOrigins(port))(origin)
		}),
		// 分块上传请求头 https://www.npmjs.com/package/huge-uploader
		middleware.WithCORSAllowHeaders("uploader-chunk-number", "uploader-chunks-total", "uploader-file-id"),
		middleware.WithCORSHeaders("X-Custom-Key"),
		middleware.WithCORSMaxAge(24*time.Hour),
	)
}

// portCORSOrigins 读取端口 CORS 白名单。未列出的端口（含 openapi 机器面）
// 一律返回空 = prod fail-secure。
func portCORSOrigins(port string) []string {
	switch port {
	case "user":
		return global.Config().Server.User.CORS.Origins
	case "admin":
		return global.Config().Server.Admin.CORS.Origins
	default:
		return nil
	}
}
