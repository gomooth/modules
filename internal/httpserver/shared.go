// Package httpserver 提供端口运行器共用能力：基础中间件链、运行期错误上报。
// 端口（user/admin/openapi）运行器据此组装各自的 gin 引擎。
package httpserver

import (
	"log/slog"
	"os"
	"syscall"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"

	"server-api/internal/global"
)

// Setup 组装端口基础中间件链（顺序不要随意调整）：
// Recovery → CORS(port) → XSSFilter → TraceContext → Metrics → HttpContext → [HttpLogger]。
// port ∈ "user"/"admin"（"openapi" 机器面不走 Setup：无 CORS/XSS，自备链）。
// 端口 HTTP 缓存不在此挂：实现归模块（account/internal/middleware），
// 由面挂载点按 [server.<port>].cache.enabled 门控自挂（路由组级选择）。
func Setup(r *gin.Engine, port string) {
	r.Use(gin.Recovery())
	r.Use(CORS(port))

	r.Use(XSSFilter())
	r.Use(TraceContext())
	r.Use(Metrics(port))
	r.Use(middleware.HttpContext())

	// 开启 http 日志
	if global.Config().App.Log.HttpLog && global.Log != nil {
		r.Use(middleware.HttpLogger(middleware.HttpLoggerOption{
			Logger:    global.Log,
			OnlyError: global.Config().App.Log.HttpLogOnlyError,
		}))
	}

	// 非调试模式下，启用发布模式
	if global.Env().IsProd() && global.Config().App.Log.Level != "debug" {
		gin.SetMode(gin.ReleaseMode)
	}
}

// ReportStartError 上报端口运行期致命错误：经自发 SIGTERM 触发 app.Manager 的
// 优雅关闭链路（逆序 Shutdown + global.Release），替代直接 log.Fatalf 杀进程
// 。
func ReportStartError(name string, err error) {
	slog.Error("port server runtime error, trigger graceful shutdown", "name", name, "err", err)
	_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
}
