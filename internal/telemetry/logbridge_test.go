// logbridge_test.go 验证 slog → OTel log 桥接的映射语义：级别折算、
// 记录字段（Body/时间戳/severity）、组扁平化、值转换与预绑定属性/组。
// 经 SimpleProcessor + 假导出器同步取回 SDK 记录，断言零时序等待。
package telemetry

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// fakeExporter 假导出器：Export 存记录副本（Clone 防后续复用串改），
// Shutdown/ForceFlush 空实现（接口占位，无副作用）。
type fakeExporter struct {
	mu      sync.Mutex
	records []sdklog.Record
}

func (f *fakeExporter) Export(_ context.Context, records []sdklog.Record) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range records {
		f.records = append(f.records, r.Clone())
	}
	return nil
}

func (f *fakeExporter) Shutdown(context.Context) error   { return nil }
func (f *fakeExporter) ForceFlush(context.Context) error { return nil }

// snapshot 返回已收到记录的副本切片（持锁读，调用方直接断言）。
func (f *fakeExporter) snapshot() []sdklog.Record {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]sdklog.Record, len(f.records))
	copy(out, f.records)
	return out
}

// newTestBridge 构建挂 SimpleProcessor 的 LoggerProvider 与桥接 handler
// （同步处理：Handle 返回即导出完成），provider 随用例关停。
func newTestBridge(t *testing.T, level slog.Level) (*slogBridge, *fakeExporter) {
	t.Helper()
	exp := &fakeExporter{}
	lp := sdklog.NewLoggerProvider(sdklog.WithProcessor(sdklog.NewSimpleProcessor(exp)))
	t.Cleanup(func() { _ = lp.Shutdown(context.Background()) })
	return newSlogBridge(lp.Logger("test"), level), exp
}

// emitRecord 直发一条无属性记录（Time 零值，检验零值时间戳兜底）。
func emitRecord(t *testing.T, b *slogBridge, level slog.Level, msg string) {
	t.Helper()
	r := slog.Record{Level: level, Message: msg}
	require.NoError(t, b.Handle(context.Background(), r))
}

// attrsOf 聚合 SDK 记录的扁平属性为键值映射。
func attrsOf(t *testing.T, rec sdklog.Record) map[string]attribute.Value {
	t.Helper()
	m := make(map[string]attribute.Value)
	rec.WalkAttributes(func(kv attribute.KeyValue) bool {
		m[string(kv.Key)] = kv.Value
		return true
	})
	return m
}

// TestBridgeSeverityMapping 级别折算表：Debug/Info/Warn/Error 原级映射，
// Error+1 越 Error 档落 Fatal、Warn-1 落 Info；标准四档 SeverityText 取
// slog 级别名（DEBUG/INFO/WARN/ERROR）。
func TestBridgeSeverityMapping(t *testing.T) {
	cases := []struct {
		name string
		in   slog.Level
		want log.Severity
		text string // 非空时同时断言 SeverityText
	}{
		{"debug", slog.LevelDebug, log.SeverityDebug, "DEBUG"},
		{"info", slog.LevelInfo, log.SeverityInfo, "INFO"},
		{"warn", slog.LevelWarn, log.SeverityWarn, "WARN"},
		{"error", slog.LevelError, log.SeverityError, "ERROR"},
		{"error+1", slog.LevelError + 1, log.SeverityFatal, ""},
		{"warn-1", slog.LevelWarn - 1, log.SeverityInfo, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, severityOf(tc.in))
			b, exp := newTestBridge(t, slog.LevelDebug)
			emitRecord(t, b, tc.in, "m")
			recs := exp.snapshot()
			require.Len(t, recs, 1)
			assert.Equal(t, tc.want, recs[0].Severity())
			if tc.text != "" {
				assert.Equal(t, tc.text, recs[0].SeverityText())
			}
		})
	}
}

// TestBridgeHandleMapsRecord 记录字段映射：msg 落 Body、零值 Time 下
// Timestamp/ObservedTimestamp 均兜底非零、属性直转、无 span ctx 不带
// trace 上下文。
func TestBridgeHandleMapsRecord(t *testing.T) {
	b, exp := newTestBridge(t, slog.LevelDebug)
	emitRecord(t, b, slog.LevelInfo, "hello")
	recs := exp.snapshot()
	require.Len(t, recs, 1)
	rec := recs[0]
	assert.Equal(t, "hello", rec.Body().AsString())
	assert.False(t, rec.Timestamp().IsZero(), "零值 Time 应兜底为当前时间")
	assert.False(t, rec.ObservedTimestamp().IsZero())
	assert.False(t, rec.TraceID().IsValid(), "无 span ctx 不应带 trace_id")

	slog.New(b).Info("with attrs", "k", "v", "n", 1)
	recs = exp.snapshot()
	require.Len(t, recs, 2)
	attrs := attrsOf(t, recs[1])
	assert.Equal(t, attribute.StringValue("v"), attrs["k"])
	assert.Equal(t, attribute.Int64Value(1), attrs["n"])
}

// TestBridgeFlattensGroups 组扁平化：嵌套组展开为点号键路径；空键非组
// 属性丢弃；空组丢弃；空键组（有子）的子属性按当前前缀提升。
func TestBridgeFlattensGroups(t *testing.T) {
	b, exp := newTestBridge(t, slog.LevelDebug)
	slog.New(b).Info("grp",
		slog.Group("g", "a", 1, slog.Group("h", "b", 2)),
		"", "lost",
		slog.Group("empty"),
		slog.Group("", "inner", 3),
	)
	recs := exp.snapshot()
	require.Len(t, recs, 1)
	attrs := attrsOf(t, recs[0])
	assert.Len(t, attrs, 3)
	assert.Equal(t, attribute.Int64Value(1), attrs["g.a"])
	assert.Equal(t, attribute.Int64Value(2), attrs["g.h.b"])
	assert.Equal(t, attribute.Int64Value(3), attrs["inner"])
}

// lazyCounter LogValuer 桩：每次求值计数 +1（验证桥内恰转译一次）。
type lazyCounter struct{ calls *int }

func (l lazyCounter) LogValue() slog.Value {
	*l.calls++
	return slog.StringValue("evaluated")
}

// TestBridgeValueConversion 值类型转换：duration 转纳秒整型、time 转
// RFC3339Nano 字符串、error 转 %+v 文本、LogValuer 惰性值恰好求值一次。
func TestBridgeValueConversion(t *testing.T) {
	b, exp := newTestBridge(t, slog.LevelDebug)
	at := time.Date(2026, 1, 2, 3, 4, 5, 600000000, time.UTC)
	boom := errors.New("boom")
	lazy := 0
	slog.New(b).Info("conv",
		slog.Duration("d", 1500*time.Millisecond),
		slog.Time("t", at),
		slog.Any("e", boom),
		slog.Any("lazy", lazyCounter{calls: &lazy}),
	)
	recs := exp.snapshot()
	require.Len(t, recs, 1)
	attrs := attrsOf(t, recs[0])
	assert.Equal(t, attribute.Int64Value(1_500_000_000), attrs["d"])
	assert.Equal(t, attribute.StringValue(at.Format(time.RFC3339Nano)), attrs["t"])
	assert.Equal(t, attribute.StringValue("boom"), attrs["e"])
	assert.Equal(t, attribute.StringValue("evaluated"), attrs["lazy"])
	assert.Equal(t, 1, lazy, "惰性值应恰好求值一次")
}

// TestBridgeWithAttrsAndWithGroup 预绑定：WithAttrs 属性按当前前缀扁平
// 后追加（组前缀变化后仍生效）；WithGroup("") 返回原实例。
func TestBridgeWithAttrsAndWithGroup(t *testing.T) {
	b, exp := newTestBridge(t, slog.LevelDebug)
	assert.Same(t, b, b.WithGroup(""), "空组名应返回原实例")
	b2 := b.WithAttrs([]slog.Attr{slog.Int("pre", 1)})
	b3 := b2.WithGroup("g")
	require.NotSame(t, b, b3, "预绑定应返回新实例")

	r := slog.Record{Level: slog.LevelInfo, Message: "scoped"}
	r.AddAttrs(slog.String("x", "y"))
	require.NoError(t, b3.Handle(context.Background(), r))

	recs := exp.snapshot()
	require.Len(t, recs, 1)
	attrs := attrsOf(t, recs[0])
	assert.Equal(t, attribute.Int64Value(1), attrs["pre"])
	assert.Equal(t, attribute.StringValue("y"), attrs["g.x"])
}

// TestBridgeEnabledThreshold 级别门：level=Warn 时 Debug 拦下、Warn 放行。
func TestBridgeEnabledThreshold(t *testing.T) {
	b, _ := newTestBridge(t, slog.LevelWarn)
	ctx := context.Background()
	assert.False(t, b.Enabled(ctx, slog.LevelDebug))
	assert.True(t, b.Enabled(ctx, slog.LevelWarn))
	assert.True(t, b.Enabled(ctx, slog.LevelError))
}

// TestBridgeCarriesTraceFromEndedSpan 已结束 span 的上下文经 Handle 的
// ctx 注入 trace_id/span_id（SDK 从 ctx 读取，与 span 生命周期无关）。
func TestBridgeCarriesTraceFromEndedSpan(t *testing.T) {
	tp := sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.AlwaysSample()))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	_, span := tp.Tracer("bridge").Start(context.Background(), "op")
	sc := span.SpanContext()
	span.End()

	b, exp := newTestBridge(t, slog.LevelDebug)
	r := slog.Record{Level: slog.LevelInfo, Message: "traced"}
	require.NoError(t, b.Handle(trace.ContextWithSpan(context.Background(), span), r))
	recs := exp.snapshot()
	require.Len(t, recs, 1)
	assert.Equal(t, sc.TraceID(), recs[0].TraceID())
	assert.Equal(t, sc.SpanID(), recs[0].SpanID())
}
