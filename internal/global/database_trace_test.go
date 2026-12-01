// Package global_test 外部测试包（testhelper import global，内部包会 import
// cycle）：验证 initCache/initLocker 的 redis client 挂链路 hook（trace
// 延后清理 T5）——cache/locker 的 redis 操作产生命令级 span。InitDataBase
// 为导出入口，行为断言（挂 hook 的对外效果）不受外部包影响。
package global_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	pkgtelemetry "github.com/gomooth/framework/telemetry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"server-api/internal/config"
	"server-api/internal/database"
	"server-api/internal/global"
	"server-api/internal/telemetry"
	"server-api/testhelper"
)

// recorderProvider pkgtelemetry.Provider 测试替身（形态沿 plugins_test.go 先例）。
type recorderProvider struct {
	tp trace.TracerProvider
}

var _ pkgtelemetry.Provider = (*recorderProvider)(nil)

func (p *recorderProvider) TracerProvider() trace.TracerProvider { return p.tp }
func (p *recorderProvider) MeterProvider() metric.MeterProvider {
	return metricnoop.NewMeterProvider()
}
func (p *recorderProvider) LoggerProvider() log.LoggerProvider { return nil }
func (p *recorderProvider) Shutdown(context.Context) error     { return nil }

// setupRecorder 装配断言用全局态并复位（t.Cleanup 纪律）。
func setupRecorder(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()

	recorder := tracetest.NewSpanRecorder()
	pkgtelemetry.SetProvider(&recorderProvider{
		tp: sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)),
	})
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(telemetry.Reset)

	return recorder
}

// hasRedisSpan 判断 recorder 中是否存在指定名称的 redis span。
func hasRedisSpan(recorder *tracetest.SpanRecorder, name string) bool {
	for _, s := range recorder.Ended() {
		if s.Name() == name {
			return true
		}
	}
	return false
}

// TestCacheAndLockerProduceRedisSpan cache/locker 的 redis client 挂 hook：
// Trace 开（RedisSpan）时 StringCacheManager 查询产生 redis get span、
// Locker 加锁产生 redis 命令 span。
func TestCacheAndLockerProduceRedisSpan(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy tier：cache/redis 集成用例，-short 单测档跳过")
	}
	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}
	// fresh-clone sqlite 开箱形态（example 配置）cache/locker 未启用：
	// 本用例需 Redis 组件，该形态 skip（组件启用环境跑真断言；
	// 组件未启用返回错误是生产语义，本 skip 不掩盖它）
	if !config.Current().Data.Cache.Enabled || !config.Current().Data.Locker.Enabled {
		t.Skip("cache/locker 未启用（sqlite 开箱形态）——本用例需 Redis 组件")
	}
	recorder := setupRecorder(t)

	config.Current().App.Trace = config.Trace{Enabled: true, RedisSpan: true}
	if err := global.InitDataBase(); err != nil {
		// 复跑（-count=2 第二迭代）全局单例已注册——DB/Cache 就绪非错误
		if !errors.Is(err, database.ErrDuplicateRegistration) {
			t.Fatalf("InitDataBase 失败: %v", err)
		}
	}

	ctx := context.Background()

	// cache：无值（Nil）也产生命令 span
	cacheManager, err := global.StringCacheManager()
	require.NoError(t, err, "cache manager 应可用")
	_, _ = cacheManager.Get(ctx, "trace-hook-probe")

	assert.True(t, hasRedisSpan(recorder, "redis get"), "cache 查询应产生 redis get span")

	// locker：一次 TryLock/UnLock 走 redis 命令
	locker, err := global.Locker()
	require.NoError(t, err, "locker 应可用")
	require.NoError(t, locker.TryLock(ctx, "trace-hook-probe-lock"), "加锁应成功")
	_ = locker.UnLock(ctx, "trace-hook-probe-lock")

	redisCmdCount := 0
	for _, s := range recorder.Ended() {
		if strings.HasPrefix(s.Name(), "redis ") {
			redisCmdCount++
		}
	}
	assert.Greater(t, redisCmdCount, 1, "locker 操作应产生 redis 命令 span（get 之外）")
}
