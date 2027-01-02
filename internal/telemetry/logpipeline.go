package telemetry

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/resource"

	"server-api/internal/config"
	"server-api/internal/logger"
)

// logRes 上报日志的资源属性补全（服务版本与运行形态）：bootstrap 装配期
// 经 SetLogResource 注入（telemetry 不依赖 internal/global），Init 消费。
var logRes struct{ version, runMode string }

// SetLogResource 记录上报日志的资源属性（service.version / app.run_mode）。
// 启动期 Init 之前调用一次；晚于 Init 的写入只影响下次 Init。
func SetLogResource(version, runMode string) {
	logRes.version = version
	logRes.runMode = runMode
}

// buildLoggerProvider 构建 OTLP/HTTP 日志管道：批量导出（队列与间隔取
// SDK 缺省，OTEL_BLRP_* 环境变量可调）+ slog 桥接 handler。
//
// endpoint 形态（与 trace/metrics 的 host:port 口径兼容）：带 URL 路径时
// 整串作 URL（无 scheme 补 https 兜底）；无路径时 host:port 直用，仅
// http:// 前缀走明文，无前缀/https:// 走 TLS。空 endpoint 不构建（告警
// 提示配置形同虚设），返回全 nil 不算错。
func buildLoggerProvider(ctx context.Context, cfg logger.LogShipConfig) (*sdklog.LoggerProvider, slog.Handler, error) {
	endpoint := strings.TrimSpace(cfg.Endpoint)
	if endpoint == "" {
		slog.Warn("[app.log.ship] enabled but endpoint is empty — logs are not shipped")
		return nil, nil, nil
	}

	var expOpts []otlploghttp.Option
	// 无 scheme 先补缺省（https，走 TLS；明文仅认 http:// 前缀）。裸
	// host:port/path 直接 url.Parse 会把 host 误判成 scheme，先补再解析；
	// 解析失败仅静默落缺省端点，必须在此拦截报错。
	if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		endpoint = "https://" + endpoint
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, nil, fmt.Errorf("[app.log.ship] endpoint 非法: %w", err)
	}
	if u.Host == "" {
		return nil, nil, fmt.Errorf("[app.log.ship] endpoint 非法: missing host in %q", endpoint)
	}
	if strings.HasPrefix(endpoint, "http://") {
		expOpts = append(expOpts, otlploghttp.WithInsecure())
	}
	if u.Path == "" || u.Path == "/" {
		// host[:port] 形态（裸根 / 亦视作无路径）：host 直用，路径走缺省
		// collector 口（/v1/logs）
		expOpts = append(expOpts, otlploghttp.WithEndpoint(u.Host))
	} else {
		// 带路径：整串作 URL，路径原样
		expOpts = append(expOpts, otlploghttp.WithEndpointURL(endpoint))
	}
	expOpts = append(expOpts, otlploghttp.WithHeaders(cfg.Headers))

	exp, err := otlploghttp.New(ctx, expOpts...)
	if err != nil {
		return nil, nil, err
	}

	level, warns := resolveShipLevel(cfg.Level, config.Current().App.Log.Level)
	for _, w := range warns {
		slog.Warn(w)
	}

	lp := sdklog.NewLoggerProvider(
		sdklog.WithResource(logResource()),
		sdklog.WithProcessor(sdklog.NewBatchProcessor(exp)),
	)
	return lp, newSlogBridge(lp.Logger("slog-bridge"), level), nil
}

// logResource 组装上报日志的资源属性（Schemaless：不掺 SDK 默认集，属性
// 即所配）——service.name（id 空回落二进制名）、service.version（非空时）、
// deployment.environment、app.run_mode。
func logResource() *resource.Resource {
	appCnf := config.Current().App
	name := appCnf.ID
	if name == "" {
		name = filepath.Base(os.Args[0])
	}
	attrs := []attribute.KeyValue{attribute.String("service.name", name)}
	if logRes.version != "" {
		attrs = append(attrs, attribute.String("service.version", logRes.version))
	}
	attrs = append(attrs,
		attribute.String("deployment.environment", appCnf.Env),
		attribute.String("app.run_mode", logRes.runMode),
	)
	return resource.NewSchemaless(attrs...)
}

// resolveShipLevel 折算上报级别：ship 级别显式且合法取之；非法告警并回落
// 本地级别；本地级别空取 info（framework 缺省）、非法告警并取 info。
func resolveShipLevel(shipLevel, localLevel string) (slog.Level, []string) {
	var warns []string

	ship := strings.TrimSpace(shipLevel)
	if ship != "" {
		var lv slog.Level
		if err := lv.UnmarshalText([]byte(ship)); err == nil {
			return lv, nil
		}
		warns = append(warns, fmt.Sprintf("[app.log.ship] invalid level %q — falling back to local log level", ship))
	}

	local := strings.TrimSpace(localLevel)
	if local == "" {
		return slog.LevelInfo, warns
	}
	var lv slog.Level
	if err := lv.UnmarshalText([]byte(local)); err != nil {
		warns = append(warns, fmt.Sprintf("[app.log] invalid level %q — falling back to info", local))
		return slog.LevelInfo, warns
	}
	return lv, warns
}
