package httpserver

import (
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"

	"server-api/internal/config"
	"server-api/internal/global"
)

// originMatcherCache prod 白名单 matcher 缓存：键=origins 快照指纹，
// 配置 Swap 后指纹变化自然失效（热更语义保留）；每请求零重复编译。
// 满容量全清重建（条目编译廉价）——防热更反复换 origins 的指纹 churn
// 无界增长，容量由机制保证而非运维行为。
const originMatcherCacheCap = 32

var (
	originMatcherMu    sync.RWMutex
	originMatcherCache = map[string]func(string) bool{}
)

func cachedOriginMatcher(origins []string) func(string) bool {
	key := strings.Join(origins, "\x00")
	originMatcherMu.RLock()
	m, ok := originMatcherCache[key]
	originMatcherMu.RUnlock()
	if ok {
		return m
	}

	m = config.OriginMatcher(origins)
	originMatcherMu.Lock()
	if len(originMatcherCache) >= originMatcherCacheCap {
		originMatcherCache = make(map[string]func(string) bool)
	}
	originMatcherCache[key] = m
	originMatcherMu.Unlock()
	return m
}

// CORS 端口跨域中间件：
//   - 本地/测试环境（[app].env 显式为 local/localhost/test/qa）：全放行；其余取值按生产处理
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

			// 本地/测试环境全放行（未识别取值按生产处理）
			if !global.Env().IsProd() {
				return true
			}

			// 生产环境白名单匹配（每请求读当前配置，可热更；matcher 按
			// origins 指纹缓存，零重复编译）
			return cachedOriginMatcher(portCORSOrigins(port))(origin)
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
