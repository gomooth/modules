package httpserver

import (
	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// TraceContext W3C traceparent 传播中间件（协议级，入 Setup 链第 4 环，
// 位于 XSSFilter 之后、HttpContext 之前）：
//   - 入站：提取请求头 traceparent/tracestate 进 request ctx——内环
//     HttpContext 的 server span 据此挂接远端父链，故提取必须早于其建链；
//   - 出站：把本次请求 span 的 traceparent 注入响应头，供调用方/网关串联排障。
//
// 出站注入经 traceResponseWriter 包装器在首次响应输出前完成：net/http 在
// WriteHeader 时快照头图，handler 刷头之后再改 Header() 客户端拿不到
// （httptest.Recorder 不冻结头图，测不出该可达性缺陷）；包装器保证注入
// 先于快照。零输出请求由 defer 兜底（见 traceResponseWriter 注释）。
// trace 关闭时全局为 noop propagator/span（SpanContext 无效），提取与
// 注入双双零副作用。
func TraceContext() gin.HandlerFunc {
	return func(c *gin.Context) {
		propagator := otel.GetTextMapPropagator()

		// 入站：远端父上下文写进 request ctx
		c.Request = c.Request.WithContext(
			propagator.Extract(c.Request.Context(), propagation.HeaderCarrier(c.Request.Header)),
		)

		// 出站：拦截首次响应输出，快照前注入 traceparent
		w := &traceResponseWriter{
			ResponseWriter: c.Writer,
			propagator:     propagator,
			ctx:            c, // 首次输出发生在 handler 期，request ctx 即 server span 上下文
		}
		c.Writer = w

		// 零输出兜底：handler 一个字节未写时，链解退后 gin 才经 c.writermem
		// 冲刷头图（绕过 c.Writer 包装器）——此刻头图仍存活，注入仍可达；
		// 已输出时 injected 已置位，此处为 no-op（杜绝刷头后注入的旧行为）。
		defer w.inject()

		c.Next()
	}
}

// traceResponseWriter 响应头注入包装器：嵌入 gin.ResponseWriter 接口
// （Status/Size/Written/Hijack/CloseNotify/Pusher 等其余方法原样转发），
// 仅覆写能触发首次输出的方法——Write/WriteString/Flush/WriteHeaderNow，
// 外加 gin 仅记录状态不落盘的 WriteHeader（一并注入，语义无害）。
type traceResponseWriter struct {
	gin.ResponseWriter
	propagator propagation.TextMapPropagator
	ctx        *gin.Context
	injected   bool
}

// inject 首次输出前把当前 span 的 traceparent 注入响应头（经嵌入的
// Header() 落到底层头图）。span 无效（trace 关闭、或早于 HttpContext 建链
// 的输出）时不注入也不置位——不加空头，且保留后续输出重试的机会。
func (w *traceResponseWriter) inject() {
	if w.injected {
		return
	}
	if !trace.SpanContextFromContext(w.ctx.Request.Context()).IsValid() {
		return
	}
	w.injected = true
	w.propagator.Inject(w.ctx.Request.Context(), propagation.HeaderCarrier(w.Header()))
}

func (w *traceResponseWriter) WriteHeader(code int) {
	w.inject()
	w.ResponseWriter.WriteHeader(code)
}

func (w *traceResponseWriter) WriteHeaderNow() {
	w.inject()
	w.ResponseWriter.WriteHeaderNow()
}

func (w *traceResponseWriter) Write(data []byte) (int, error) {
	w.inject()
	return w.ResponseWriter.Write(data)
}

func (w *traceResponseWriter) WriteString(s string) (int, error) {
	w.inject()
	return w.ResponseWriter.WriteString(s)
}

func (w *traceResponseWriter) Flush() {
	w.inject()
	w.ResponseWriter.Flush()
}
