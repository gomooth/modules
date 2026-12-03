// Package telemetry 进程级可观测性装配：读取 [app.trace]/[app.metrics]
// 配置构建 OTel sdk TracerProvider/MeterProvider（trace：ParentBased +
// TraceIDRatioBased 采样、可选 OTLP 导出；metrics：OTLP 周期导出 +
// Prometheus 独立出口），并注册进 pkg framework/telemetry 全局（第三方
// 库与业务打点经 otel 全局 TracerProvider/MeterProvider 同步受益）。
//
// 依赖方向：config + pkg；不依赖 internal/global——Release 生命周期
// 注册（Shutdown 挂钩）在平台装配层完成。
package telemetry

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	pkgtelemetry "github.com/gomooth/framework/telemetry"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	otelprom "go.opentelemetry.io/otel/exporters/prometheus"
	"go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"server-api/internal/config"
)

// otelProvider 自实现 pkgtelemetry.Provider：trace/metrics 两信号各自
// 独立装配——开启的信号返回 sdk provider，关闭的返回 noop 实例（非
// nil：pkg SetProvider 同步 otel 全局时不判空，noop 保零开销语义）。
type otelProvider struct {
	tp trace.TracerProvider
	mp metric.MeterProvider
}

var _ pkgtelemetry.Provider = (*otelProvider)(nil)

func (p *otelProvider) TracerProvider() trace.TracerProvider { return p.tp }
func (p *otelProvider) MeterProvider() metric.MeterProvider  { return p.mp }

// LoggerProvider 返回 nil（pkg 契约：可选信号，可能为 nil）。
func (p *otelProvider) LoggerProvider() log.LoggerProvider { return nil }

// Shutdown 关停两信号的 sdk provider（flush 已积压 span/指标）；noop
// 实例无 Shutdown 方法（类型断言跳过）。任一失败聚合返回。
func (p *otelProvider) Shutdown(ctx context.Context) error {
	var errs []error
	if s, ok := p.tp.(interface{ Shutdown(context.Context) error }); ok {
		errs = append(errs, s.Shutdown(ctx))
	}
	if s, ok := p.mp.(interface{ Shutdown(context.Context) error }); ok {
		errs = append(errs, s.Shutdown(ctx))
	}
	return errors.Join(errs...)
}

var (
	mu          sync.Mutex
	current     *otelProvider
	promHandler http.Handler // Prometheus 出口 handler；未构建为 nil
)

// PromHandler 返回 Prometheus 出口 handler（服务自定义 registry 上的
// 指标，/metrics 渲染）。未构建（metrics 关闭或 prom_addr 空）时返回
// nil，调用侧判 nil 跳过监听。
func PromHandler() http.Handler {
	mu.Lock()
	defer mu.Unlock()
	return promHandler
}

// Init 装配全局可观测性。幂等：重复调用先 Shutdown 旧 provider（flush
// 已积压 span/指标）再建新的。trace/metrics 双关（enabled 均为 false）
// 时零副作用返回 nil，pkg 全局保持 noop provider（零开销）；两信号
// 各自独立开关，关闭的一侧保持 noop。
func Init() error {
	traceCnf := config.Current().App.Trace
	metricsCnf := config.Current().App.Metrics
	if !traceCnf.Enabled && !metricsCnf.Enabled {
		return nil
	}

	mu.Lock()
	defer mu.Unlock()

	if current != nil {
		_ = current.Shutdown(context.Background())
		current = nil
		promHandler = nil
		pkgtelemetry.SetProvider(nil)
	}

	p := &otelProvider{
		tp: tracenoop.NewTracerProvider(),
		mp: metricnoop.NewMeterProvider(),
	}

	if traceCnf.Enabled {
		tp, err := buildTracerProvider(traceCnf)
		if err != nil {
			return err
		}
		p.tp = tp
	}

	if metricsCnf.Enabled {
		// 双空出口告警：enabled 但 otlp_endpoint 与 prom_addr 均空时构建
		// 零 reader provider——指标全丢弃且无感知（对照 trace ratio 缺省
		// 告警先例；不报错：保留理论上只做内存计数的场景）
		if metricsCnf.OtlpEndpoint == "" && metricsCnf.PromAddr == "" {
			slog.Warn("[app.metrics] enabled but otlp_endpoint and prom_addr both empty — metrics have no exporter (all dropped); configure either one to export")
		}
		mp, handler, err := buildMeterProvider(metricsCnf)
		if err != nil {
			return err
		}
		p.mp = mp
		promHandler = handler
	}

	current = p
	pkgtelemetry.SetProvider(p)

	// W3C TraceContext 跨服务传播（父 span 上下文随请求头接力）；
	// 仅 trace 开启时设置（metrics-only 无 span 上下文可传播）
	if traceCnf.Enabled {
		otel.SetTextMapPropagator(propagation.TraceContext{})
	}

	// otel 内部错误（导出失败等）路由进 slog，替代默认 stderr 刷屏
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		slog.Error("otel error", "err", err)
	}))

	return nil
}

// buildTracerProvider 构建 trace 侧 sdk TracerProvider。
func buildTracerProvider(cnf config.Trace) (*sdktrace.TracerProvider, error) {
	opts := []sdktrace.TracerProviderOption{
		// 采样决策独立于 processor：endpoint 空时 span 仍按此 recording，仅不上报
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(clampRatio(cnf.SampleRatio)))),
	}

	// endpoint 非空才注册导出（前缀语义见 normalizeOtlpEndpoint）
	endpoint, insecure := normalizeOtlpEndpoint(cnf.OtlpEndpoint)
	if endpoint != "" {
		exporterOpts := []otlptracehttp.Option{otlptracehttp.WithEndpoint(endpoint)}
		if insecure {
			exporterOpts = append(exporterOpts, otlptracehttp.WithInsecure())
		}
		exp, err := otlptracehttp.New(context.Background(), exporterOpts...)
		if err != nil {
			return nil, err
		}
		// sdk v1.44.0 的批量导出选项名为 WithBatcher（注册 BatchSpanProcessor）
		opts = append(opts, sdktrace.WithBatcher(exp))
	}

	return sdktrace.NewTracerProvider(opts...), nil
}

// buildMeterProvider 构建 metrics 侧 sdk MeterProvider，双出口各自独立
// 门控：otlp_endpoint 非空 → OTLP 周期导出（与 trace 同管道语义）；
// prom_addr 非空 → Prometheus 出口（自定义 registry + 内建 ManualReader，
// 返回 /metrics handler；未构建返回 nil）。
func buildMeterProvider(cnf config.Metrics) (*sdkmetric.MeterProvider, http.Handler, error) {
	var opts []sdkmetric.Option

	// OTLP 出口：周期导出（默认 60s 间隔；Shutdown 终末 flush）
	endpoint, insecure := normalizeOtlpEndpoint(cnf.OtlpEndpoint)
	if endpoint != "" {
		exporterOpts := []otlpmetrichttp.Option{otlpmetrichttp.WithEndpoint(endpoint)}
		if insecure {
			exporterOpts = append(exporterOpts, otlpmetrichttp.WithInsecure())
		}
		exp, err := otlpmetrichttp.New(context.Background(), exporterOpts...)
		if err != nil {
			return nil, nil, err
		}
		opts = append(opts, sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exp)))
	}

	// Prometheus 出口：自定义 registry（不污染全局 DefaultRegisterer），
	// exporter 内建 ManualReader——每次 scrape 即时收集，无需后台周期；
	// handler 交给 bootstrap 运行器挂独立端口（仿 pprof 形态）
	var handler http.Handler
	if cnf.PromAddr != "" {
		reg := prometheus.NewRegistry()
		exp, err := otelprom.New(otelprom.WithRegisterer(reg))
		if err != nil {
			return nil, nil, err
		}
		opts = append(opts, sdkmetric.WithReader(exp))
		handler = promhttp.HandlerFor(reg, promhttp.HandlerOpts{})
	}

	return sdkmetric.NewMeterProvider(opts...), handler, nil
}

// normalizeOtlpEndpoint 归一 OTLP endpoint（trace/metrics 同语义）：
// http:// 前缀剥离走明文（WithInsecure，生产走内网或反代终结 TLS）；
// https:// 前缀剥离走 TLS（不传 WithInsecure——生产自签需反代终结或
// 系统信任证书）；无前缀按 host:port 明文。空串 = 不上报。
func normalizeOtlpEndpoint(endpoint string) (host string, insecure bool) {
	if strings.HasPrefix(endpoint, "https://") {
		return strings.TrimPrefix(endpoint, "https://"), false
	}
	return strings.TrimPrefix(endpoint, "http://"), true
}

// Shutdown 关停当前 provider（flush OTLP 后）并将 pkg 全局复位为 noop、
// 清空 Prometheus 出口。幂等：未装配或已关停时仅复位全局，返回 nil。
func Shutdown(ctx context.Context) error {
	mu.Lock()
	defer mu.Unlock()

	if current == nil {
		promHandler = nil
		pkgtelemetry.SetProvider(nil)
		return nil
	}

	err := current.Shutdown(ctx)
	current = nil
	promHandler = nil
	pkgtelemetry.SetProvider(nil)
	return err
}

// Reset 重置全局态（仅测试用）：不 flush、直接清空包内 provider 并将
// pkg 全局复位 noop，避免用例间污染。
func Reset() {
	mu.Lock()
	defer mu.Unlock()

	current = nil
	promHandler = nil
	pkgtelemetry.SetProvider(nil)
}

// clampRatio 采样率越界收敛：<0 视 0、>1 视 1。
func clampRatio(ratio float64) float64 {
	switch {
	case ratio < 0:
		return 0
	case ratio > 1:
		return 1
	default:
		return ratio
	}
}
