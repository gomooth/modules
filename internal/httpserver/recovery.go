package httpserver

import (
	"errors"
	"net/http"
	"runtime/debug"
	"syscall"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel/trace"

	"server-api/internal/global"
)

// Recovery panic 恢复中间件（协议级，恒居链首）：
//   - handler panic 经全局日志落文件（含堆栈与 panic 值）——gin.Recovery
//     只写 stderr、日志采集通道不可见，本件为其替代；trace_id 显式提取：
//     panic 展开序（LIFO）下本件执行时内环 HttpContext 的 span 已 End，
//     Injector（门=span.IsRecording）不再注入，须 SpanContextFromContext
//     直取（不受 End 影响）拼入日志属性；
//   - 静默族（对齐 gin 语义）：panic 值为 error 且 errors.Is 命中
//     EPIPE/ECONNRESET/http.ErrAbortHandler——断连或哨兵中断非故障，
//     降级 Warn 短行、不打堆栈、不写 500（连接已死写不出）；
//   - 其余 panic：Error 级（method/path/ip/panic/stack/trace_id）+
//     AbortWithStatus(500)。
//
// 访问日志与打点中间件在 panic 时跳过（HttpLogger/Metrics 无 defer），
// 本件日志已含 method/path，感知不缺角。
func Recovery() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if r := recover(); r != nil {
				if isQuietPanic(r) {
					// 静默族与同函数错误分支一致：带请求链路 ctx（trace_id 随行）
					global.Log.WarnContext(c.Request.Context(), "http handler quiet panic",
						"path", c.Request.URL.Path,
						"panic", r,
					)
					c.Abort()
					return
				}

				attrs := []any{
					"method", c.Request.Method,
					"path", c.Request.URL.Path,
					"ip", c.ClientIP(),
					"panic", r,
					"stack", string(debug.Stack()),
				}
				if sc := trace.SpanContextFromContext(c.Request.Context()); sc.IsValid() {
					attrs = append(attrs, "trace_id", sc.TraceID().String(), "span_id", sc.SpanID().String())
				}
				global.Log.ErrorContext(c.Request.Context(), "http handler panic", attrs...)

				c.AbortWithStatus(http.StatusInternalServerError)
			}
		}()
		c.Next()
	}
}

// isQuietPanic 静默族判定（对齐 gin.Recovery 的 isBrokenPipe 同集）：
// panic 值为 error 且断连（EPIPE/ECONNRESET）或哨兵（ErrAbortHandler）。
func isQuietPanic(r any) bool {
	err, ok := r.(error)
	if !ok {
		return false
	}
	return errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, http.ErrAbortHandler)
}
