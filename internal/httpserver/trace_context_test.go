package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	pkgtelemetry "github.com/gomooth/framework/telemetry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"server-api/internal/config"
	"server-api/internal/telemetry"
	"server-api/testhelper"
)

// setupTraceEngine 行为测试共用装配：内存态开 trace（SampleRatio=1 全采样）
// → telemetry.Init（设全局 propagator 与 provider）→ gin 测试引擎挂完整
// Setup 链 + /probe 探针路由（handler 写响应体——首字节输出即冻结头图，
// 正是「客户端实际收到 traceparent」的判据场景）。handlerTraceID 回收
// 探针 span 的 TraceID。provider 复位经 t.Cleanup 挂到测试函数收尾
// （helper 内 defer 会随 helper 返回提前触发，把 provider 复位回 noop）。
func setupTraceEngine(t *testing.T) (*gin.Engine, *string) {
	t.Helper()

	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}
	config.Current().App.Trace = config.Trace{Enabled: true, SampleRatio: 1}
	t.Cleanup(telemetry.Reset)
	require.NoError(t, telemetry.Init(), "telemetry.Init 应成功（trace 已开）")

	gin.SetMode(gin.TestMode)
	r := gin.New()
	Setup(r, "user")

	handlerTraceID := new(string)
	r.GET("/probe", func(c *gin.Context) {
		*handlerTraceID = trace.SpanFromContext(c.Request.Context()).SpanContext().TraceID().String()
		c.String(http.StatusOK, "ok")
	})
	return r, handlerTraceID
}

// doRealRequest 起 httptest.NewServer 发真实 HTTP 请求：响应头经 net/http
// 的 WriteHeader 快照——httptest.NewRecorder 不冻结头图、事后改 Header()
// 仍会出现在 Result() 里，验证不了「客户端实际拿到 traceparent」的可达性
// （此缺陷即由 doRealRequest 修复）。返回已收到的响应。
func doRealRequest(t *testing.T, r *gin.Engine, req *http.Request) *http.Response {
	t.Helper()

	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	// 相对路径请求锚定到真实服务地址（请求头已提前注入 traceparent，不受影响）
	req.URL.Scheme = "http"
	req.URL.Host = srv.Listener.Addr().String()

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err, "真实 HTTP 请求应成功")
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// TestTraceContextExtractsParentHeader 合法 traceparent（测试自建 span 生成）：
// HttpContext 建的 server span 挂入站父链（同 TraceID、新 SpanID），
// 客户端实际收到的响应头 traceparent 回写同一 TraceID（真实 HTTP 头图快照）。
func TestTraceContextExtractsParentHeader(t *testing.T) {
	r, handlerTraceID := setupTraceEngine(t)

	// 自建 span 注入请求头，模拟上游服务传播
	parentCtx, parentSpan := pkgtelemetry.Tracer("trace-context-test").Start(context.Background(), "test-parent")
	req, err := http.NewRequest(http.MethodGet, "/probe", nil)
	require.NoError(t, err)
	otel.GetTextMapPropagator().Inject(parentCtx, propagation.HeaderCarrier(req.Header))
	parentSpan.End()

	// 前置条件：traceparent 形如 version-traceid-spanid-flags
	parts := strings.Split(req.Header.Get("traceparent"), "-")
	require.Len(t, parts, 4, "traceparent 头应 4 段: %s", req.Header.Get("traceparent"))
	headerTraceID, headerSpanID := parts[1], parts[2]

	resp := doRealRequest(t, r, req)

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, headerTraceID, *handlerTraceID, "server span 应挂入站父链（同 TraceID）")
	respTP := resp.Header.Get("traceparent")
	require.NotEmpty(t, respTP, "客户端应实际收到 traceparent 响应头")
	respParts := strings.Split(respTP, "-")
	assert.Equal(t, headerTraceID, respParts[1], "响应头 traceparent 应回写同一 TraceID")
	assert.NotEqual(t, headerSpanID, respParts[2], "server span 应有自己的 SpanID（子 span 而非透传父）")
}

// TestTraceContextGarbageHeaderStartsNewRoot 非法 traceparent（"not-a-traceparent"）：
// 不 panic（Recovery 会吞 panic 变 500，200 即未 panic），server span 为新根
// （有效 32 hex TraceID，与垃圾头无关），客户端实际收到的 traceparent 与其一致。
func TestTraceContextGarbageHeaderStartsNewRoot(t *testing.T) {
	r, handlerTraceID := setupTraceEngine(t)

	req, err := http.NewRequest(http.MethodGet, "/probe", nil)
	require.NoError(t, err)
	req.Header.Set("traceparent", "not-a-traceparent")

	resp := doRealRequest(t, r, req)

	assert.Equal(t, http.StatusOK, resp.StatusCode, "垃圾头不应 panic")
	assert.Regexp(t, `^[0-9a-f]{32}$`, *handlerTraceID, "server span 应为有效新根 TraceID")
	respTP := resp.Header.Get("traceparent")
	require.NotEmpty(t, respTP, "客户端应实际收到 traceparent 响应头")
	assert.Contains(t, respTP, *handlerTraceID, "响应头 traceparent 应含新根 TraceID")
	assert.NotEqual(t, "not-a-traceparent", respTP, "垃圾头不应被原样回写")
}

// TestTraceContextHeaderReachableWithoutBody 零响应体场景：handler 仅设状态码
// 不写字节，gin 在链解退后才冲刷头图（绕过 c.Writer 包装器的路径）——
// 零输出兜底注入应保证客户端仍实际收到 traceparent。
func TestTraceContextHeaderReachableWithoutBody(t *testing.T) {
	r, handlerTraceID := setupTraceEngine(t)

	r.GET("/probe-empty", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	req, err := http.NewRequest(http.MethodGet, "/probe-empty", nil)
	require.NoError(t, err)

	resp := doRealRequest(t, r, req)

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	respTP := resp.Header.Get("traceparent")
	require.NotEmpty(t, respTP, "零响应体时客户端也应收到 traceparent（兜底注入）")
	assert.Contains(t, respTP, *handlerTraceID, "兜底注入的 traceparent 应与 server span 同链")
}
