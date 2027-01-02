// Package telemetry_test 验证 internal/telemetry 装配语义：[app.trace] 三分支
// （禁用 noop / 无 endpoint 采样记录 / 采样率 0 全丢弃）+ OTLP 导出 +
// 不可达 endpoint 容错（错误路由进 slog 而非默认刷屏）。
//
// 被测 API 为 telemetry.Init/Shutdown/Reset；pkg 全局态（GetProvider/Tracer）
// 经别名 pkgtelemetry 访问。
package telemetry_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	pkgtelemetry "github.com/gomooth/framework/telemetry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"

	"server-api/internal/config"
	"server-api/internal/logger"
	"server-api/internal/telemetry"
	"server-api/testhelper"
)

// capturedRequest 假 collector 收到的一次导出请求。
type capturedRequest struct {
	Method      string
	Path        string
	ContentType string
	Body        []byte
}

// TestInitDisabledNoopProvider Trace.Enabled=false：Init 返回 nil 且不装配，
// pkg 全局 provider 保持 noop——span 不 recording（零开销）。
func TestInitDisabledNoopProvider(t *testing.T) {
	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}
	config.Current().App.Trace = config.Trace{Enabled: false}
	defer telemetry.Reset()

	require.NoError(t, telemetry.Init())

	tracer := pkgtelemetry.GetProvider().TracerProvider().Tracer("test")
	_, span := tracer.Start(context.Background(), "s")
	defer span.End()
	assert.False(t, span.IsRecording(), "禁用时 pkg 全局应为 noop provider")
}

// TestInitEnabledNoEndpointRecordingSpan Enabled=true、OtlpEndpoint=""：
// 不注册任何 processor，但 span 是否 recording 只取决于采样决策——
// AlwaysOn 下 span.IsRecording()==true 且不 panic。
func TestInitEnabledNoEndpointRecordingSpan(t *testing.T) {
	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}
	config.Current().App.Trace = config.Trace{Enabled: true, SampleRatio: 1}
	defer telemetry.Reset()

	require.NoError(t, telemetry.Init())

	_, span := pkgtelemetry.Tracer("t").Start(context.Background(), "s")
	assert.True(t, span.IsRecording(), "无 endpoint 采样决策独立于 processor")
	span.End()
}

// TestInitSampleRatioZeroDropsAll SampleRatio=0：TraceIDRatioBased(0) 全丢弃。
func TestInitSampleRatioZeroDropsAll(t *testing.T) {
	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}
	config.Current().App.Trace = config.Trace{Enabled: true, SampleRatio: 0}
	defer telemetry.Reset()

	require.NoError(t, telemetry.Init())

	_, span := pkgtelemetry.Tracer("t").Start(context.Background(), "s")
	assert.False(t, span.IsRecording(), "采样率 0 应丢弃所有 span")
	span.End()
}

// TestInitEnabledWithEndpointExports OtlpEndpoint 指向 httptest 假 collector
// （POST /v1/traces 返回 200）：Shutdown flush 后假 collector 收到非空
// protobuf body。
func TestInitEnabledWithEndpointExports(t *testing.T) {
	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}

	var mu sync.Mutex
	var reqs []capturedRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		reqs = append(reqs, capturedRequest{
			Method:      r.Method,
			Path:        r.URL.Path,
			ContentType: r.Header.Get("Content-Type"),
			Body:        body,
		})
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// httptest.URL 形如 http://127.0.0.1:port：剥离 scheme 取 host:port
	endpoint := strings.TrimPrefix(srv.URL, "http://")
	config.Current().App.Trace = config.Trace{
		Enabled:      true,
		OtlpEndpoint: endpoint,
		SampleRatio:  1,
	}
	defer telemetry.Reset()

	require.NoError(t, telemetry.Init())

	_, span := pkgtelemetry.Tracer("t").Start(context.Background(), "s")
	span.End()

	// Shutdown 触发 flush（BSP 关停时 drain 终末导出）
	require.NoError(t, telemetry.Shutdown(context.Background()))

	mu.Lock()
	defer mu.Unlock()
	require.NotEmpty(t, reqs, "假 collector 应收到导出请求")
	for _, rq := range reqs {
		assert.Equal(t, http.MethodPost, rq.Method)
		assert.Equal(t, "/v1/traces", rq.Path)
		assert.NotEmpty(t, rq.Body, "protobuf body 非空")
	}
	assert.Contains(t, reqs[0].ContentType, "protobuf")
}

// TestInitUnreachableEndpointStillSucceeds OtlpEndpoint 指向已关闭端口：
// Init 返回 nil，且 otel.SetErrorHandler 已被设置——导出失败经 otel.Handle
// 路由进 slog（capture 验证），不走默认 stderr 刷屏。
func TestInitUnreachableEndpointStillSucceeds(t *testing.T) {
	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}

	// 先占一个空闲端口再立刻关闭：后续连接即 connection refused
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	endpoint := l.Addr().String()
	require.NoError(t, l.Close())

	config.Current().App.Trace = config.Trace{
		Enabled:      true,
		OtlpEndpoint: endpoint,
		SampleRatio:  1,
	}
	defer telemetry.Reset()

	require.NoError(t, telemetry.Init(), "不可达 endpoint 不应让 Init 失败")

	var buf bytes.Buffer
	orig := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelError})))
	defer slog.SetDefault(orig)
	// otel 错误行只落本地形态日志器（LocalOnly，不经远端扇出）：清掉它让输出回落到
	// 这里捕获的 slog.Default()
	logger.ResetLocalOnlyForTest()

	_, span := pkgtelemetry.Tracer("t").Start(context.Background(), "s")
	span.End()
	// 导出失败在 BSP 关停 drain 中同步完成并被路由（返回值本身不构成断言目标）
	_ = telemetry.Shutdown(context.Background())

	assert.Contains(t, buf.String(), "otel error", "错误应路由进 slog 而非默认刷屏")
	assert.Contains(t, buf.String(), "connection refused", "导出失败应进入错误处理器")

	// 兜底确定性验证：handler 已安装（直接触发一条经全局 ErrorHandler 的错误，
	// 不依赖真实导出失败的错误文案）
	buf.Reset()
	otel.Handle(errors.New("fake otel error"))
	assert.Contains(t, buf.String(), "fake otel error")
}

// TestInitHttpsEndpointAccepted https 前缀被接受（TLS 模式）：Init 成功且
// 导出失败（端口不可达）被错误处理器路由——与明文用例同收尾行为，锁定
// https:// 分支不炸、不当作明文 endpoint。secure/明文语义由 WithInsecure
// 选项决定，SDK 不暴露 endpoint 解析结果，黑盒不可区分（行为锁定用例）。
func TestInitHttpsEndpointAccepted(t *testing.T) {
	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	endpoint := "https://" + l.Addr().String()
	require.NoError(t, l.Close())

	config.Current().App.Trace = config.Trace{
		Enabled:      true,
		OtlpEndpoint: endpoint,
		SampleRatio:  1,
	}
	defer telemetry.Reset()

	require.NoError(t, telemetry.Init(), "https 前缀 endpoint 不应让 Init 失败")

	var buf bytes.Buffer
	orig := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelError})))
	defer slog.SetDefault(orig)
	// otel 错误行只落本地形态日志器（LocalOnly，不经远端扇出）：清掉它让输出回落到
	// 这里捕获的 slog.Default()
	logger.ResetLocalOnlyForTest()

	_, span := pkgtelemetry.Tracer("t").Start(context.Background(), "s")
	span.End()
	_ = telemetry.Shutdown(context.Background())

	assert.Contains(t, buf.String(), "otel error", "错误应路由进 slog（导出尝试已发生）")
}

// TestMetricsEnabledNoSinkWarns metrics enabled 但双出口（otlp_endpoint/
// prom_addr）均空：零 reader provider 静默构建——指标全丢弃且无感知
// （配置以为有产出）。启动期应告警一条（对照 trace ratio 缺省告警先例）。
func TestMetricsEnabledNoSinkWarns(t *testing.T) {
	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}

	saved := config.Current().App.Metrics
	config.Current().App.Metrics = config.Metrics{Enabled: true}
	defer func() { config.Current().App.Metrics = saved }()
	defer telemetry.Reset()

	var buf bytes.Buffer
	orig := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	defer slog.SetDefault(orig)

	require.NoError(t, telemetry.Init())
	assert.Contains(t, buf.String(), "metrics", "双空出口应在启动期告警")
}
