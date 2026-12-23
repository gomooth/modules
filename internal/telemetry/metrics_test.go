// Package telemetry_test 补充 [app.metrics] 装配语义验证：双出口
// （OTLP / Prometheus）构建、三态门控（trace/metrics 各自独立 enabled）、
// 幂等重建与 Shutdown 复位。全局态清理纪律见 testing-standard：
// t.Cleanup(telemetry.Reset)，helper 内 defer 复位会提前触发。
package telemetry_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	pkgtelemetry "github.com/gomooth/framework/telemetry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"server-api/internal/config"
	"server-api/internal/telemetry"
	"server-api/testhelper"
)

// setMetricsConfig 改内存态 [app.trace]/[app.metrics] 并登记复位
// （App.Metrics 会被本文件用例变更，telemetry_test.go 的用例不自行
// 覆盖该字段——不复位会污染它们的 Init 语义）。
func setMetricsConfig(t *testing.T, traceCnf config.Trace, metricsCnf config.Metrics) {
	t.Helper()
	origTrace := config.Current().App.Trace
	origMetrics := config.Current().App.Metrics
	config.Current().App.Trace = traceCnf
	config.Current().App.Metrics = metricsCnf
	t.Cleanup(func() {
		config.Current().App.Trace = origTrace
		config.Current().App.Metrics = origMetrics
	})
}

// TestMetricsDisabledKeepsNoop metrics.enabled=false（trace 也关）：
// Init 返回 nil 且零副作用——pkg 与 otel 全局 meter provider 均保持
// noop（零开销），PromHandler 未构建。
func TestMetricsDisabledKeepsNoop(t *testing.T) {
	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}
	// 前序用例（含本包其他文件）可能装配过真实 provider：先归位 noop
	// 再验证「不再装配」的零副作用语义（IsType 断言依赖归位后的全局态）
	telemetry.Reset()
	t.Cleanup(telemetry.Reset)
	setMetricsConfig(t, config.Trace{Enabled: false}, config.Metrics{Enabled: false})

	require.NoError(t, telemetry.Init())

	assert.IsType(t, metricnoop.NewMeterProvider(), otel.GetMeterProvider(),
		"metrics 关闭时 otel 全局 meter 应保持 noop")
	assert.IsType(t, metricnoop.NewMeterProvider(), pkgtelemetry.GetProvider().MeterProvider(),
		"metrics 关闭时 pkg 全局 meter 应保持 noop")
	assert.Nil(t, telemetry.PromHandler(), "未装配不应提供 Prometheus handler")
}

// TestMetricsPromBuildsProvider enabled=true + prom_addr 非空（trace 关）：
// PromHandler 非 nil；provider 的 TracerProvider 为 noop（非 nil）、
// MeterProvider 为实装 sdk——计数器经 otel 全局记录后，真实 HTTP 抓取
// /metrics 可见 prometheus 渲染的 c_total（counter 后缀 _total）。
func TestMetricsPromBuildsProvider(t *testing.T) {
	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}
	t.Cleanup(telemetry.Reset)
	// prom_addr 仅是 Init 侧出口门控（非监听地址）：本用例由 httptest
	// 承载 handler，Init 不监听任何端口
	setMetricsConfig(t,
		config.Trace{Enabled: false},
		config.Metrics{Enabled: true, PromAddr: "127.0.0.1:6061"},
	)

	require.NoError(t, telemetry.Init())

	h := telemetry.PromHandler()
	require.NotNil(t, h, "prom_addr 非空且 enabled 时应构建 Prometheus 出口")

	// 装配语义钉死：trace 关 + metrics 开 → TracerProvider 返回 noop 实例
	// （非 nil，framework SetProvider 同步全局不判空崩溃），span 不 recording
	assert.IsType(t, tracenoop.NewTracerProvider(), pkgtelemetry.GetProvider().TracerProvider(),
		"trace 关闭时 TracerProvider 应为 noop 实例而非 nil")
	tracer := pkgtelemetry.GetProvider().TracerProvider().Tracer("test")
	_, span := tracer.Start(context.Background(), "s")
	assert.False(t, span.IsRecording(), "trace 关闭时 span 不应 recording")
	span.End()

	// 计数一次：经 framework SetProvider 同步的 otel 全局 meter 出数
	ctr, err := otel.Meter("test").Int64Counter("c")
	require.NoError(t, err)
	ctr.Add(context.Background(), 1)

	// 真实 HTTP 抓取（ResponseRecorder 验证不了 scrape 行为）：/metrics
	// 响应体含 c_total（prometheus 对 OTel counter 追加 _total 后缀）
	srv := httptest.NewServer(h)
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/metrics")
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, string(body), "c_total", "/metrics 应渲染已记录的 counter")
}

// TestMetricsOTLPOnlyBuildsWithoutProm enabled=true + otlp_endpoint 非空 +
// prom_addr=""：Init 成功（otlphttp 构造不发包、不监听端口），
// PromHandler 为 nil——纯 OTLP 出口形态，无本地监听。
func TestMetricsOTLPOnlyBuildsWithoutProm(t *testing.T) {
	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}
	t.Cleanup(telemetry.Reset)
	setMetricsConfig(t,
		config.Trace{Enabled: false},
		config.Metrics{Enabled: true, OtlpEndpoint: "127.0.0.1:4318"},
	)

	require.NoError(t, telemetry.Init(), "otlp_endpoint 非空应成功构建 OTLP 出口")
	assert.Nil(t, telemetry.PromHandler(), "prom_addr 为空时不应构建 Prometheus 出口")
}

// TestInitIdempotentRebuild 连续两次 Init + 一次 Shutdown 均返回 nil：
// 幂等语义沿用 trace 侧（重复 Init 先 Shutdown 旧 provider 再建新的），
// 扩展至 metrics——重建后 PromHandler 恢复非 nil，Shutdown 后复位 nil。
func TestInitIdempotentRebuild(t *testing.T) {
	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}
	t.Cleanup(telemetry.Reset)
	setMetricsConfig(t,
		config.Trace{Enabled: false},
		config.Metrics{Enabled: true, PromAddr: "127.0.0.1:6061"},
	)

	require.NoError(t, telemetry.Init())
	require.NotNil(t, telemetry.PromHandler())

	require.NoError(t, telemetry.Init(), "重复 Init 应先关停旧的再重建")
	require.NotNil(t, telemetry.PromHandler(), "重建后 Prometheus 出口应恢复")

	require.NoError(t, telemetry.Shutdown(context.Background()))
	assert.Nil(t, telemetry.PromHandler(), "Shutdown 后 promHandler 应复位 nil")
}
