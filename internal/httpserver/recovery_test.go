package httpserver

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"syscall"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/telemetry"
	"server-api/testhelper"
)

// withBufferLog 临时替换 global.Log 为 buffer 文本 logger（t.Cleanup 复位）。
func withBufferLog(t *testing.T) *bytes.Buffer {
	t.Helper()

	var buf bytes.Buffer
	prev := global.Log
	global.Log = slog.New(slog.NewTextHandler(&buf, nil))
	t.Cleanup(func() { global.Log = prev })
	return &buf
}

func TestRecovery_PanicReturns500AndLogs(t *testing.T) {
	buf := withBufferLog(t)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Recovery())
	r.GET("/boom", func(*gin.Context) { panic("boom") })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/boom", nil)
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code, "panic 请求应返回 500")
	assert.Contains(t, buf.String(), "http handler panic", "应落 panic 日志")
	assert.Contains(t, buf.String(), "boom", "日志应含 panic 值")
	assert.Contains(t, buf.String(), "stack", "日志应含堆栈")
	assert.Contains(t, buf.String(), "/boom", "日志应含请求路径")
}

func TestRecovery_LogsTraceID(t *testing.T) {
	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}
	config.Current().App.Trace = config.Trace{Enabled: true, SampleRatio: 1}
	t.Cleanup(telemetry.Reset)
	require.NoError(t, telemetry.Init(), "telemetry.Init 应成功（trace 已开）")
	buf := withBufferLog(t)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Recovery())
	r.Use(TraceContext())
	r.Use(middleware.HttpContext())
	handlerTraceID := new(string)
	r.GET("/boom", func(c *gin.Context) {
		*handlerTraceID = trace.SpanFromContext(c.Request.Context()).SpanContext().TraceID().String()
		panic("boom")
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/boom", nil)
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	require.NotEmpty(t, *handlerTraceID, "handler 侧应持有 span")
	assert.Contains(t, buf.String(), *handlerTraceID, "panic 日志应显式携带 trace_id（span 已 End、Injector 不注入）")
}

func TestRecovery_ErrAbortHandlerQuiet(t *testing.T) {
	buf := withBufferLog(t)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Recovery())
	r.GET("/abort", func(*gin.Context) { panic(http.ErrAbortHandler) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/abort", nil)
	r.ServeHTTP(w, req)

	// 哨兵 panic（对齐 gin 静默族语义）：不打堆栈、不写 500
	assert.NotEqual(t, http.StatusInternalServerError, w.Code, "哨兵 panic 不应写 500")
	assert.NotContains(t, buf.String(), "http handler panic", "哨兵 panic 不落 panic 主体日志")
	assert.NotContains(t, buf.String(), "stack", "哨兵 panic 不打堆栈")
}

func TestRecovery_BrokenPipeWarn(t *testing.T) {
	buf := withBufferLog(t)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Recovery())
	r.GET("/broken", func(*gin.Context) { panic(syscall.EPIPE) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/broken", nil)
	r.ServeHTTP(w, req)

	assert.Contains(t, buf.String(), "level=WARN", "断连 panic 应降级 Warn 短行")
	assert.NotContains(t, buf.String(), "stack", "断连 panic 不打堆栈")
}
