package httpserver

import (
	"log/slog"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

const (
	// meterName 指标仪表归属（otel 全局 MeterProvider 的消费方标识）。
	meterName = "server-api.http"
	// metricRequests 请求计数器名（Prometheus 渲染为 http_server_requests_total）。
	metricRequests = "http.server.requests"
	// metricDuration 请求延迟直方图名，单位秒（Prometheus 渲染为
	// http_server_request_duration_seconds 系列）。
	metricDuration = "http.server.request.duration"
	// routeUnmatched 未匹配路由的 route 标签值：FullPath 为空时兜底——
	// 防空标签聚合失真，也防具体路径入标签推高基数。
	routeUnmatched = "unmatched"
)

var (
	metricsOnce sync.Once
	reqTotal    metric.Int64Counter
	reqDuration metric.Float64Histogram
)

// httpInstruments 惰性装配指标仪表（sync.Once 全进程一次，三端口共享）：
// 经 otel 全局 API 取 meter——metrics 开启时为 telemetry 装配的 sdk
// MeterProvider（OTLP+Prometheus 双出口），关闭时为 noop（打点零开销）。
// 创建失败仅记日志并沿用返回的句柄（otel 契约：出错时返回可用 noop
// instrument 而非 nil；固定合法名实际不会失败）。
func httpInstruments() (metric.Int64Counter, metric.Float64Histogram) {
	metricsOnce.Do(func() {
		m := otel.Meter(meterName)

		var err error
		reqTotal, err = m.Int64Counter(metricRequests, metric.WithDescription(
			"完成处理的 HTTP 请求数（port/method/route/status 维度）",
		))
		if err != nil {
			slog.Error("create requests counter failed", "name", metricRequests, "err", err)
		}
		reqDuration, err = m.Float64Histogram(metricDuration,
			metric.WithDescription("HTTP 请求处理耗时"),
			metric.WithUnit("s"),
		)
		if err != nil {
			slog.Error("create request duration histogram failed", "name", metricDuration, "err", err)
		}
	})
	return reqTotal, reqDuration
}

// Metrics HTTP 请求指标中间件（协议级，入 Setup 链第 5 环，位于
// TraceContext 之后、HttpContext 之前）：
//   - 计数 http.server.requests + 直方图 http.server.request.duration（s），
//     attrs 四维 port/method/route/status；
//   - route 取路由模板（RouteLabel，防高基数）；status 于 c.Next() 之后
//     取 c.Writer.Status()；时长自 Next 前起点计；
//   - 打点 ctx 用 c.Request.Context()：Next 返回时内环 HttpContext 已把
//     server span 写入 request ctx（trace 同链时指标自带 span 上下文）。
//
// 恒挂链、不按 metrics 配置摘除（链形状锁稳定）：关闭时全局 provider
// 为 noop，Add/Record 近零开销。仅消费 otel API——全局 MeterProvider 由
// internal/telemetry 装配，本包不 import otel SDK。
func Metrics(port string) gin.HandlerFunc {
	return func(c *gin.Context) {
		counter, histogram := httpInstruments()

		start := time.Now()
		c.Next()

		attrs := []attribute.KeyValue{
			attribute.String("port", port),
			attribute.String("method", c.Request.Method),
			attribute.String("route", RouteLabel(c)),
			attribute.Int("status", c.Writer.Status()),
		}
		ctx := c.Request.Context()
		counter.Add(ctx, 1, metric.WithAttributes(attrs...))
		histogram.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(attrs...))
	}
}

// RouteLabel 指标 route 标签口径（导出小函数供测试）：命中路由返回 gin
// 路由模板（c.FullPath()——具体路径不入标签，防高基数）；未匹配路由
// （404 链）模板为空，回落常量 "unmatched"。
func RouteLabel(c *gin.Context) string {
	if p := c.FullPath(); p != "" {
		return p
	}
	return routeUnmatched
}
