package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"testing"

	pkgtelemetry "github.com/gomooth/framework/telemetry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTraceAwareAccessLogger(t *testing.T) {
	t.Run("nil 输入返回 nil", func(t *testing.T) {
		assert.Nil(t, TraceAwareAccessLogger(nil))
	})

	t.Run("span 结束后补注 trace_id 与 span_id，录制中不重复注入", func(t *testing.T) {
		enableTraceInMemory(t)

		ctx, span := pkgtelemetry.Tracer("access-log-test").Start(context.Background(), "op")
		sc := span.SpanContext()
		require.True(t, span.IsRecording(), "构造自证：span 正在录制")
		require.True(t, sc.IsValid(), "构造自证：SpanContext 有效")

		// 录制中：本包装不追加属性（避免与框架注入器重复）
		var recordingBuf bytes.Buffer
		l1 := TraceAwareAccessLogger(slog.New(slog.NewJSONHandler(&recordingBuf, nil)))
		l1.InfoContext(ctx, "during")

		var during map[string]any
		require.NoError(t, json.Unmarshal(recordingBuf.Bytes(), &during))
		assert.NotContains(t, during, "trace_id", "span 仍在录制时包装层不应重复注入 trace_id")
		assert.NotContains(t, during, "span_id", "span 仍在录制时包装层不应重复注入 span_id")

		// 结束后：IsRecording 为 false 但 SpanContext 仍有效，本包装补注
		span.End()
		require.False(t, span.IsRecording(), "构造自证：span 已结束")

		var endedBuf bytes.Buffer
		l2 := TraceAwareAccessLogger(slog.New(slog.NewJSONHandler(&endedBuf, nil)))
		l2.InfoContext(ctx, "after")

		var after map[string]any
		require.NoError(t, json.Unmarshal(endedBuf.Bytes(), &after))
		assert.Equal(t, sc.TraceID().String(), after["trace_id"])
		assert.Equal(t, sc.SpanID().String(), after["span_id"])

		// WithAttrs 派生后仍保持补注语义
		var attrsBuf bytes.Buffer
		l3 := TraceAwareAccessLogger(slog.New(slog.NewJSONHandler(&attrsBuf, nil))).With("k", "v")
		l3.InfoContext(ctx, "with-attrs")

		var withAttrs map[string]any
		require.NoError(t, json.Unmarshal(attrsBuf.Bytes(), &withAttrs))
		assert.Equal(t, sc.TraceID().String(), withAttrs["trace_id"])
		assert.Equal(t, sc.SpanID().String(), withAttrs["span_id"])
		assert.Equal(t, "v", withAttrs["k"])
	})

	t.Run("无 span 时不注入", func(t *testing.T) {
		var buf bytes.Buffer
		l := TraceAwareAccessLogger(slog.New(slog.NewJSONHandler(&buf, nil)))
		l.InfoContext(context.Background(), "plain")

		var entry map[string]any
		require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
		assert.NotContains(t, entry, "trace_id")
		assert.NotContains(t, entry, "span_id")
	})
}

// readMsgLine 依次试读候选日志文件，取含 msg=<name> 的 JSON 行原文（跨午夜时
// 候选含两个日期文件）。
func readMsgLine(t *testing.T, files []string, msg string) string {
	t.Helper()

	for _, logFile := range files {
		data, err := os.ReadFile(logFile)
		if err != nil {
			continue // 候选缺失：跨午夜时日志在另一日期文件
		}
		for _, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, `"msg":"`+msg+`"`) {
				return line
			}
		}
	}
	t.Fatalf("落盘日志应含 msg=%s 行: %v", msg, files)
	return ""
}

// TestTraceAwareAccessLoggerOnProductionLogger 以生产构造的日志器
// （logger.New，filelog handler 链内含链路注入器）为底：span 录制中由原注入器
// 注入、包装不重复加；span 结束后由包装补注——两态下 trace_id 与 span_id 各
// 恰好出现一次且值一致。
func TestTraceAwareAccessLoggerOnProductionLogger(t *testing.T) {
	enableTraceInMemory(t)

	dir, d0 := replaceDefaultLogger(t)

	ctx, span := pkgtelemetry.Tracer("access-log-prod").Start(context.Background(), "op")
	sc := span.SpanContext()
	require.True(t, span.IsRecording(), "构造自证：span 正在录制")
	require.True(t, sc.IsValid(), "构造自证：SpanContext 有效")

	// span 录制中：原注入器注入，包装不重复加
	l := TraceAwareAccessLogger(slog.Default())
	l.InfoContext(ctx, "during")

	span.End()

	// span 结束后：原注入器不再注入，包装补注恰一次
	l.InfoContext(ctx, "after")

	for _, tc := range []struct {
		msg  string
		want string
	}{
		{"during", "span 录制中"},
		{"after", "span 结束后"},
	} {
		line := readMsgLine(t, logFileCandidates(dir, d0), tc.msg)
		assert.Equal(t, 1, strings.Count(line, `"trace_id":"`), "%s：trace_id 应恰好出现一次: %q", tc.want, line)
		assert.Equal(t, 1, strings.Count(line, `"span_id":"`), "%s：span_id 应恰好出现一次: %q", tc.want, line)
		var entry map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &entry), "日志行应可解析: %q", line)
		assert.Equal(t, sc.TraceID().String(), entry["trace_id"], tc.want)
		assert.Equal(t, sc.SpanID().String(), entry["span_id"], tc.want)
	}
}
