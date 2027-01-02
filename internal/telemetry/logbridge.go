package telemetry

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"
)

// slogBridge 将 slog 记录转写为 OTel log 记录（桥接 handler，挂进日志
// fan-out 即随写随报）。链路 ctx 由 Handle 原样透传——SDK 在 Emit 内从
// ctx 读取 span 上下文注入 trace_id/span_id，桥不感知。
//
// 组语义：嵌套 slog 组扁平化为点号键路径（g.h.b）；空键非组属性与空组
// 丢弃；空键组（有子）的子属性按当前前缀提升。预绑定属性（WithAttrs）
// 与未闭合组前缀（WithGroup）在新实例上生效，原实例不变。
type slogBridge struct {
	logger log.Logger           // OTel 日志记录发射端
	level  slog.Level           // 上报级别门（Enabled 判定下限）
	attrs  []attribute.KeyValue // WithAttrs 预绑定的扁平属性
	prefix string               // WithGroup 未闭合分组前缀（"g." 形态）
}

var _ slog.Handler = (*slogBridge)(nil)

// newSlogBridge 构建桥接 handler（level 即上报级别门）。
func newSlogBridge(l log.Logger, level slog.Level) *slogBridge {
	return &slogBridge{logger: l, level: level}
}

// Enabled 报告该级别是否达到上报门限。
func (b *slogBridge) Enabled(_ context.Context, l slog.Level) bool {
	return l >= b.level
}

// Handle 转写单条 slog 记录并发射（同步返回，错误恒 nil——桥不吞日志：
// 上报失败由导出器自行重试/路由 otel 错误处理器）。
func (b *slogBridge) Handle(ctx context.Context, r slog.Record) error {
	now := time.Now()
	ts := r.Time
	if ts.IsZero() {
		ts = now
	}

	rec := log.Record{}
	rec.SetTimestamp(ts)
	rec.SetObservedTimestamp(now)
	rec.SetSeverity(severityOf(r.Level))
	rec.SetSeverityText(r.Level.String())
	rec.SetBody(attribute.StringValue(r.Message))

	kvs := make([]attribute.KeyValue, 0, len(b.attrs)+r.NumAttrs())
	kvs = append(kvs, b.attrs...)
	r.Attrs(func(a slog.Attr) bool {
		kvs = append(kvs, flattenAttr(a, b.prefix)...)
		return true
	})
	rec.AddAttributes(kvs...)

	b.logger.Emit(ctx, rec)
	return nil
}

// WithAttrs 追加预绑定属性（按当前分组前缀扁平化），返回新实例。
func (b *slogBridge) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return b
	}
	kvs := make([]attribute.KeyValue, 0, len(attrs))
	for _, a := range attrs {
		kvs = append(kvs, flattenAttr(a, b.prefix)...)
	}
	nb := *b
	nb.attrs = make([]attribute.KeyValue, 0, len(b.attrs)+len(kvs))
	nb.attrs = append(nb.attrs, b.attrs...)
	nb.attrs = append(nb.attrs, kvs...)
	return &nb
}

// WithGroup 追加未闭合分组前缀；空组名返回原实例（slog Handler 契约）。
func (b *slogBridge) WithGroup(name string) slog.Handler {
	if name == "" {
		return b
	}
	nb := *b
	nb.prefix = b.prefix + name + "."
	return &nb
}

// flattenAttr 将单个 slog 属性扁平化为 OTel 键值切片（组展开、子级带
// 前缀接力）。返回空切片表示丢弃：空键非组属性与空组。
func flattenAttr(a slog.Attr, prefix string) []attribute.KeyValue {
	a.Value = a.Value.Resolve()
	if a.Value.Kind() == slog.KindGroup {
		group := a.Value.Group()
		if len(group) == 0 {
			return nil
		}
		sub := prefix
		if a.Key != "" {
			sub += a.Key + "."
		}
		var out []attribute.KeyValue
		for _, ga := range group {
			out = append(out, flattenAttr(ga, sub)...)
		}
		return out
	}
	if a.Key == "" {
		return nil
	}
	return []attribute.KeyValue{{Key: attribute.Key(prefix + a.Key), Value: toAttrValue(a.Value)}}
}

// severityOf 折算 slog 级别为 OTel severity：Debug 以下 Debug、Warn 以下
// Info、Error 以下 Warn、Error 本档 Error、越 Error 档（自定义高档位）Fatal。
func severityOf(l slog.Level) log.Severity {
	switch {
	case l < slog.LevelInfo:
		return log.SeverityDebug
	case l < slog.LevelWarn:
		return log.SeverityInfo
	case l < slog.LevelError:
		return log.SeverityWarn
	case l <= slog.LevelError:
		return log.SeverityError
	default:
		return log.SeverityFatal
	}
}

// toAttrValue 折算 slog 值为 OTel 属性值：标量直译；duration 记纳秒
// 整型、time 记 RFC3339Nano 文本（保时区与亚秒精度）；其余（含 error）
// 走 %+v 文本兜底。
func toAttrValue(v slog.Value) attribute.Value {
	v = v.Resolve()
	switch v.Kind() {
	case slog.KindBool:
		return attribute.BoolValue(v.Bool())
	case slog.KindInt64:
		return attribute.Int64Value(v.Int64())
	case slog.KindFloat64:
		return attribute.Float64Value(v.Float64())
	case slog.KindString:
		return attribute.StringValue(v.String())
	case slog.KindDuration:
		return attribute.Int64Value(v.Duration().Nanoseconds())
	case slog.KindTime:
		return attribute.StringValue(v.Time().Format(time.RFC3339Nano))
	default:
		return attribute.StringValue(fmt.Sprintf("%+v", v.Any()))
	}
}
