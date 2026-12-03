package httpserver

import (
	"context"
	"log/slog"

	"go.opentelemetry.io/otel/trace"
)

// TraceAwareAccessLogger 包装访问日志器，为已结束的 span 补注 trace_id 与 span_id。
//
// 访问日志件（HttpLogger）位于 BodyLimit 与 HttpContext 之外层，它在 c.Next() 链解后
// 才调用 InfoContext：此时内环 HttpContext 的 defer span.End() 已触发、span.IsRecording()
// 为 false，框架日志器的链路注入器不再注入。本包装在 span 已停止录制但 SpanContext
// 仍有效时，按与框架注入器相同的键名与格式补齐两项属性；span 仍在录制时原样透传，
// 不重复注入。
func TraceAwareAccessLogger(base *slog.Logger) *slog.Logger {
	if base == nil {
		return nil
	}
	return slog.New(&endedSpanTraceHandler{next: base.Handler()})
}

type endedSpanTraceHandler struct {
	next slog.Handler
}

func (h *endedSpanTraceHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *endedSpanTraceHandler) Handle(ctx context.Context, r slog.Record) error {
	span := trace.SpanFromContext(ctx)
	if !span.IsRecording() {
		if sc := span.SpanContext(); sc.IsValid() {
			r = r.Clone()
			r.AddAttrs(
				slog.String("trace_id", sc.TraceID().String()),
				slog.String("span_id", sc.SpanID().String()),
			)
		}
	}
	return h.next.Handle(ctx, r)
}

func (h *endedSpanTraceHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &endedSpanTraceHandler{next: h.next.WithAttrs(attrs)}
}

func (h *endedSpanTraceHandler) WithGroup(name string) slog.Handler {
	return &endedSpanTraceHandler{next: h.next.WithGroup(name)}
}
