// logpipeline_test.go 验证 OTLP/HTTP 日志管道：假 collector（httptest）+
// protobuf 解码断言资源属性/头透传/请求路径；endpoint 形态分支（明文
// http://、无前缀 TLS、带路径 URL、非法拒绝）与 Init/Shutdown/Reset 的
// 装配语义。凡对上 httptest（明文）的 endpoint 一律 http:// 前缀。
package telemetry

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	pblog "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/proto"

	"server-api/internal/config"
	"server-api/internal/logger"
)

// shipReq 假 collector 收到的一次导出请求。
type shipReq struct {
	method string
	path   string
	header http.Header
	body   []byte
}

// shipServer httptest 假 OTLP 端点：登记请求（header 克隆防连接复用后
// 复写），地址以 http:// 前缀整串暴露（明文接入点直用）。
type shipServer struct {
	url string // http://host:port

	mu   sync.Mutex
	reqs []shipReq
}

func newShipServer(t *testing.T) *shipServer {
	t.Helper()
	s := &shipServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.reqs = append(s.reqs, shipReq{method: r.Method, path: r.URL.Path, header: r.Header.Clone(), body: body})
		s.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

func (s *shipServer) snapshot() []shipReq {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]shipReq, len(s.reqs))
	copy(out, s.reqs)
	return out
}

// setShipConfig 保存并改写内存态 [app.trace]/[app.metrics]（双关）与
// [app.log]（Ship 段注入）并在用例结束复位。
func setShipConfig(t *testing.T, ship logger.LogShipConfig) {
	t.Helper()
	origTrace := config.Current().App.Trace
	origMetrics := config.Current().App.Metrics
	origLog := config.Current().App.Log
	config.Current().App.Trace = config.Trace{Enabled: false}
	config.Current().App.Metrics = config.Metrics{Enabled: false}
	config.Current().App.Log = logger.LogConfig{Ship: ship}
	t.Cleanup(func() {
		config.Current().App.Trace = origTrace
		config.Current().App.Metrics = origMetrics
		config.Current().App.Log = origLog
	})
}

// resetShipResource 复位 SetLogResource 写入的包级资源值（用例结束登记）。
func resetShipResource(t *testing.T) {
	t.Helper()
	t.Cleanup(func() { logRes = struct{ version, runMode string }{} })
}

// captureWarns 以最小级别 Warn 捕获缺省 slog 输出并登记复原。
func captureWarns(t *testing.T) *bytes.Buffer {
	t.Helper()
	buf := &bytes.Buffer{}
	orig := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(orig) })
	return buf
}

// TestBuildLoggerProviderExportsOverHTTPWithHeaders 主路径：http:// 假端点
// 构建管道，Handle 一条记录 Shutdown 后端点收到 1 次 POST /v1/logs，
// 头透传（含空值头）、资源属性四键齐全、记录 Body 与级别映射正确。
func TestBuildLoggerProviderExportsOverHTTPWithHeaders(t *testing.T) {
	srv := newShipServer(t)
	Reset()
	t.Cleanup(Reset)
	SetLogResource("v1.2.3", "worker")
	resetShipResource(t)

	origID := config.Current().App.ID
	origEnv := config.Current().App.Env
	config.Current().App.ID = "svc-x"
	config.Current().App.Env = "qa"
	t.Cleanup(func() {
		config.Current().App.ID = origID
		config.Current().App.Env = origEnv
	})

	cfg := logger.LogShipConfig{
		Enabled:  true,
		Endpoint: srv.url,
		Headers: map[string]string{
			"Authorization": "Basic abc",
			"topic_id":      "t",
			"X-Empty":       "",
		},
	}
	lp, h, err := buildLoggerProvider(context.Background(), cfg)
	require.NoError(t, err)
	require.NotNil(t, lp)
	require.NotNil(t, h)
	t.Cleanup(func() { _ = lp.Shutdown(context.Background()) })

	r := slog.Record{Level: slog.LevelInfo, Message: "ship probe"}
	require.NoError(t, h.Handle(context.Background(), r))
	require.NoError(t, lp.Shutdown(context.Background()))

	reqs := srv.snapshot()
	require.Len(t, reqs, 1)
	rq := reqs[0]
	assert.Equal(t, http.MethodPost, rq.method)
	assert.Equal(t, "/v1/logs", rq.path)
	assert.Contains(t, rq.header.Get("Content-Type"), "protobuf")
	assert.Equal(t, "Basic abc", rq.header.Get("Authorization"))
	assert.Equal(t, "t", rq.header.Get("topic_id"))
	_, ok := rq.header["X-Empty"]
	assert.True(t, ok, "空值头键应存在（空值照传）")

	var payload pblog.ExportLogsServiceRequest
	require.NoError(t, proto.Unmarshal(rq.body, &payload))
	require.Len(t, payload.GetResourceLogs(), 1)
	resAttrs := map[string]string{}
	for _, kv := range payload.GetResourceLogs()[0].GetResource().GetAttributes() {
		resAttrs[kv.GetKey()] = kv.GetValue().GetStringValue()
	}
	assert.Equal(t, map[string]string{
		"service.name":           "svc-x",
		"service.version":        "v1.2.3",
		"deployment.environment": "qa",
		"app.run_mode":           "worker",
	}, resAttrs)

	logRecords := payload.GetResourceLogs()[0].GetScopeLogs()[0].GetLogRecords()
	require.Len(t, logRecords, 1)
	assert.Equal(t, "ship probe", logRecords[0].GetBody().GetStringValue())
	assert.Equal(t, logspb.SeverityNumber_SEVERITY_NUMBER_INFO, logRecords[0].GetSeverityNumber())
}

// TestBuildLoggerProviderNoPrefixDefaultsToTLS 无前缀 endpoint 走 TLS：
// 先入队一条记录使导出必发起——TLS 对明文假端点握手必败、请求永不落地；
// TLS 握手错属连接级失败、不在重试之列（仅 HTTP 429/502/503/504 按退避
// 窗口重试），Export 即刻返回——下方 2s 超时 ctx 仅安全网，Shutdown 报错
// 忽略。若回归成明文（如复用 normalizeOtlpEndpoint 的无前缀 insecure 语
// 义），同一记录会以一次请求落地，本用例即红。
func TestBuildLoggerProviderNoPrefixDefaultsToTLS(t *testing.T) {
	srv := newShipServer(t)
	Reset()
	t.Cleanup(Reset)

	cfg := logger.LogShipConfig{Enabled: true, Endpoint: strings.TrimPrefix(srv.url, "http://")}
	lp, h, err := buildLoggerProvider(context.Background(), cfg)
	require.NoError(t, err)
	require.NotNil(t, lp)
	require.NotNil(t, h)

	r := slog.Record{Level: slog.LevelInfo, Message: "tls probe"}
	require.NoError(t, h.Handle(context.Background(), r))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = lp.Shutdown(ctx)

	assert.Empty(t, srv.snapshot(), "无前缀应走 TLS：对明文端点请求应零落地")
}

// TestBuildLoggerProviderEndpointWithURLPath 带路径 endpoint：http:// 前缀
// 时路径原样送达；无 scheme 的 host:port/path 构造不报错（补 https 兜底）；
// 裸根尾斜杠视作无路径、落缺省 collector 口。
func TestBuildLoggerProviderEndpointWithURLPath(t *testing.T) {
	srv := newShipServer(t)
	Reset()
	t.Cleanup(Reset)

	cfg := logger.LogShipConfig{Enabled: true, Endpoint: srv.url + "/opentelemetry/v1/logs"}
	lp, h, err := buildLoggerProvider(context.Background(), cfg)
	require.NoError(t, err)
	require.NotNil(t, lp)
	require.NotNil(t, h)
	t.Cleanup(func() { _ = lp.Shutdown(context.Background()) })

	r := slog.Record{Level: slog.LevelInfo, Message: "path probe"}
	require.NoError(t, h.Handle(context.Background(), r))
	require.NoError(t, lp.Shutdown(context.Background()))

	reqs := srv.snapshot()
	require.Len(t, reqs, 1)
	assert.Equal(t, "/opentelemetry/v1/logs", reqs[0].path)

	cfgNoScheme := logger.LogShipConfig{Enabled: true, Endpoint: strings.TrimPrefix(srv.url, "http://") + "/opentelemetry/v1/logs"}
	lp2, _, err := buildLoggerProvider(context.Background(), cfgNoScheme)
	require.NoError(t, err, "无 scheme 带路径 endpoint 构造不应报错")
	require.NotNil(t, lp2)
	t.Cleanup(func() { _ = lp2.Shutdown(context.Background()) })

	t.Run("trailing slash", func(t *testing.T) {
		cfgRoot := logger.LogShipConfig{Enabled: true, Endpoint: srv.url + "/"}
		lp3, h3, err := buildLoggerProvider(context.Background(), cfgRoot)
		require.NoError(t, err, "尾斜杠裸根构造不应报错")
		require.NotNil(t, lp3)
		require.NotNil(t, h3)
		t.Cleanup(func() { _ = lp3.Shutdown(context.Background()) })

		r := slog.Record{Level: slog.LevelInfo, Message: "root probe"}
		require.NoError(t, h3.Handle(context.Background(), r))
		require.NoError(t, lp3.Shutdown(context.Background()))

		reqs := srv.snapshot()
		require.Len(t, reqs, 2)
		assert.Equal(t, "/v1/logs", reqs[1].path, "尾斜杠裸根应落缺省 collector 口而非 /")
	})
}

// TestBuildLoggerProviderRejectsInvalidEndpoint 非法 endpoint 拒绝构建
// （错误含 endpoint）；空 endpoint 告警（含 ship/endpoint）并返回全 nil。
func TestBuildLoggerProviderRejectsInvalidEndpoint(t *testing.T) {
	Reset()
	t.Cleanup(Reset)

	_, _, err := buildLoggerProvider(context.Background(),
		logger.LogShipConfig{Enabled: true, Endpoint: "https://bad host"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "endpoint")

	buf := captureWarns(t)
	lp, h, err := buildLoggerProvider(context.Background(), logger.LogShipConfig{Enabled: true})
	require.NoError(t, err)
	assert.Nil(t, lp)
	assert.Nil(t, h)
	assert.Contains(t, buf.String(), "ship")
	assert.Contains(t, buf.String(), "endpoint")
}

// TestInitShipEnabledEmptyEndpointWarns ship 开但 endpoint 空：Init 幂等
// 返回 nil 并告警（含 ship/endpoint），零装配。
func TestInitShipEnabledEmptyEndpointWarns(t *testing.T) {
	setShipConfig(t, logger.LogShipConfig{Enabled: true})
	Reset()
	t.Cleanup(Reset)
	buf := captureWarns(t)

	require.NoError(t, Init())

	assert.Contains(t, buf.String(), "ship")
	assert.Contains(t, buf.String(), "endpoint")
	// 接口与 nil 直接相等断言（assert.Nil 对类型化 nil 指针同样放行，
	// 钉死「不落类型化 nil」契约；失败时打印实际值辅助定位）
	assert.True(t, ShipHandler() == nil, "ShipHandler 应为 nil 接口, got %#v", ShipHandler())
	assert.True(t, current.LoggerProvider() == nil, "LoggerProvider 应为 nil 接口, got %#v", current.LoggerProvider())
}

// TestInitShipEnabledTraceDisabledWarns trace 关 + ship 开：告警提示上报
// 日志无 trace_id，管道照常装配（handler/provider 均非 nil）。
func TestInitShipEnabledTraceDisabledWarns(t *testing.T) {
	srv := newShipServer(t)
	setShipConfig(t, logger.LogShipConfig{Enabled: true, Endpoint: srv.url})
	Reset()
	t.Cleanup(Reset)
	buf := captureWarns(t)

	require.NoError(t, Init())

	assert.Contains(t, buf.String(), "trace")
	assert.NotNil(t, ShipHandler())
	assert.NotNil(t, current.LoggerProvider())
}

// TestInitShipLevelInvalidFallsBackWithWarn ship 级别非法：告警含原值并
// 回落本地级别（error）——Error 放行、Warn 拦下。
func TestInitShipLevelInvalidFallsBackWithWarn(t *testing.T) {
	srv := newShipServer(t)
	setShipConfig(t, logger.LogShipConfig{Enabled: true, Endpoint: srv.url, Level: "verbose"})
	config.Current().App.Log.Level = "error"
	Reset()
	t.Cleanup(Reset)
	buf := captureWarns(t)

	require.NoError(t, Init())

	assert.Contains(t, buf.String(), "verbose")
	h := ShipHandler()
	require.NotNil(t, h)
	ctx := context.Background()
	assert.True(t, h.Enabled(ctx, slog.LevelError))
	assert.False(t, h.Enabled(ctx, slog.LevelWarn))
}

// TestInitShipLevelEmptyUsesLocalLevel ship 级别缺省：取本地级别（warn）。
func TestInitShipLevelEmptyUsesLocalLevel(t *testing.T) {
	srv := newShipServer(t)
	setShipConfig(t, logger.LogShipConfig{Enabled: true, Endpoint: srv.url})
	config.Current().App.Log.Level = "warn"
	Reset()
	t.Cleanup(Reset)

	require.NoError(t, Init())

	h := ShipHandler()
	require.NotNil(t, h)
	ctx := context.Background()
	assert.True(t, h.Enabled(ctx, slog.LevelWarn))
	assert.False(t, h.Enabled(ctx, slog.LevelInfo))
}

// TestInitShipShutdownFlushesTailAndClearsHandler 关停终末 flush：关停前
// 最后一条经 handler 的记录随 Shutdown 送达端点，handler 复位为 nil。
func TestInitShipShutdownFlushesTailAndClearsHandler(t *testing.T) {
	srv := newShipServer(t)
	setShipConfig(t, logger.LogShipConfig{Enabled: true, Endpoint: srv.url})
	Reset()
	t.Cleanup(Reset)

	require.NoError(t, Init())
	h := ShipHandler()
	require.NotNil(t, h)

	r := slog.Record{Level: slog.LevelInfo, Message: "tail probe"}
	require.NoError(t, h.Handle(context.Background(), r))
	require.NoError(t, Shutdown(context.Background()))

	assert.True(t, ShipHandler() == nil, "ShipHandler 应为 nil 接口, got %#v", ShipHandler())
	reqs := srv.snapshot()
	require.Len(t, reqs, 1)
	assert.Contains(t, string(reqs[0].body), "tail probe")
}

// TestResetClearsShipHandler Reset 直接清空 ship handler（不 flush）。
func TestResetClearsShipHandler(t *testing.T) {
	srv := newShipServer(t)
	setShipConfig(t, logger.LogShipConfig{Enabled: true, Endpoint: srv.url})
	Reset()
	t.Cleanup(Reset)

	require.NoError(t, Init())
	require.NotNil(t, ShipHandler())

	Reset()
	assert.True(t, ShipHandler() == nil, "ShipHandler 应为 nil 接口, got %#v", ShipHandler())
}
