package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	pkgtelemetry "github.com/gomooth/framework/telemetry"
	"github.com/gomooth/mq"
	mqredis "github.com/gomooth/mq-redis"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/logger"
	"server-api/internal/mqhelper"
	"server-api/internal/telemetry"
	"server-api/testhelper"
)

// 集成冒烟：trace 开启后一条请求贯穿 Setup 链——handler 经
// slog 默认 logger 打的日志行带 trace_id/span_id（pkg filelog handler 链内
// Injector 注入）、客户端实际收到的响应头含 traceparent；trace 关闭则双双
// 零副作用。另含 MQ 生产传播冒烟（redis JSON payload 注入，两条：引擎直连
// 与平台 mqhelper 装配路径）。

// enableTraceInMemory 内存态开 trace（SampleRatio=1 全采样）并 Init：
// provider 复位挂 t.Cleanup（教训：helper 内 defer 会随 helper 返回
// 提前触发，把 provider 复位回 noop，链路断在测试收尾前）。
func enableTraceInMemory(t *testing.T) {
	t.Helper()

	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}
	config.Current().App.Trace = config.Trace{Enabled: true, SampleRatio: 1}
	t.Cleanup(telemetry.Reset)
	require.NoError(t, telemetry.Init(), "telemetry.Init 应成功（trace 已开）")
}

// replaceDefaultLogger 构造 JSON 落盘探针 logger 并临时替换 slog 默认 logger，
// 返回日志文件路径。Injector 在 pkg filelog handler 链内（internal 包不可
// import），故断言经落盘行读取（internal/logger format_test 先例）；还原挂
// t.Cleanup 而非 helper 内 defer——探针 handler 经 slog 默认 logger 落盘，
// helper 返回即还原会丢掉 handler 期写入。
//
// 返回日志目录与写入前日期：写入发生在 helper 返回之后的请求处理期，
// 跨午夜窗口下（写入跨过 0 点）当日文件是 d1、探针落盘在 d0——调用侧在
// 请求完成后经 logFileCandidates 拼两个候选依次试读。
func replaceDefaultLogger(t *testing.T) (dir, dateBefore string) {
	t.Helper()

	dir = t.TempDir()
	l := logger.New(logger.LogConfig{
		Dir:        dir,
		Level:      "debug",
		FormatText: "json",
	}, "trace-it")

	old := slog.Default()
	t.Cleanup(func() { slog.SetDefault(old) })
	slog.SetDefault(l)

	return filepath.Join(dir, "trace-it"), time.Now().Format("2006-01-02")
}

// logFileCandidates 写入前日期 d0 与读文件时日期拼候选路径（同刻去重）。
// dir 为日志子目录（logger 名，如 trace-it）。
func logFileCandidates(dir, d0 string) []string {
	d1 := time.Now().Format("2006-01-02")
	if d0 == d1 {
		return []string{filepath.Join(dir, d0+".log")}
	}
	return []string{filepath.Join(dir, d0+".log"), filepath.Join(dir, d1+".log")}
}

// readHitLine 依次试读候选日志文件，取 msg=hit 的 JSON 行并解析（每日
// 文件名，pkg filelog DailyStack 默认；跨午夜时候选含两个日期文件）。
func readHitLine(t *testing.T, files []string) map[string]any {
	t.Helper()

	for _, logFile := range files {
		data, err := os.ReadFile(logFile)
		if err != nil {
			continue // 候选缺失：跨午夜时探针在另一日期文件
		}
		for _, line := range strings.Split(string(data), "\n") {
			if !strings.Contains(line, `"msg":"hit"`) {
				continue
			}
			var hit map[string]any
			require.NoError(t, json.Unmarshal([]byte(line), &hit), "hit 行应可 JSON 解析: %q", line)
			return hit
		}
	}
	t.Fatalf("落盘日志应含 msg=hit 行: %v", files)
	return nil
}

// newTraceProbeEngine 探针引擎：完整 Setup 链 + /probe 路由（handler 日志 +
// 写响应体——首字节输出即冻结头图，正是可达性判据场景）。
func newTraceProbeEngine() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	Setup(r, "user")
	r.GET("/probe", func(c *gin.Context) {
		slog.InfoContext(c.Request.Context(), "hit")
		c.String(http.StatusOK, "ok")
	})
	return r
}

// TestTraceEndToEndHttpRequestLogCarriesIDs 端到端：Init → Setup 链 → handler
// slog.*Context 日志 → Injector 注入 → 客户端响应头。断言日志行 trace_id/
// span_id 与客户端实际收到的 traceparent 同链同 span（真实 HTTP 头图快照，
// Recorder 验证不了可达性）。
func TestTraceEndToEndHttpRequestLogCarriesIDs(t *testing.T) {
	enableTraceInMemory(t)

	logDir, d0 := replaceDefaultLogger(t)
	r := newTraceProbeEngine()

	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	resp, err := http.Get(srv.URL + "/probe")
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()

	// 客户端实际收到的响应头含 traceparent
	tp := resp.Header.Get("traceparent")
	require.NotEmpty(t, tp, "客户端应实际收到 traceparent 响应头")
	parts := strings.Split(tp, "-")
	require.Len(t, parts, 4, "traceparent 形如 version-traceid-spanid-flags: %s", tp)

	// 日志行带 trace_id/span_id，且与响应头同链同 span
	hit := readHitLine(t, logFileCandidates(logDir, d0))
	assert.Equal(t, parts[1], hit["trace_id"], "日志 trace_id 应与响应头 traceparent 同 TraceID")
	assert.Equal(t, parts[2], hit["span_id"], "日志 span_id 应为同一 server span")
}

// lockedBuffer 并发安全内存缓冲区（httptest.NewServer 服务端协程与测试主协程隔离）。
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestTraceEndToEndAccessLogCarriesIDs 端到端：访问日志件位于 BodyLimit/HttpContext
// 之外层，链解发出访问日志时内环 span 已结束——访问日志行仍须带 trace_id/span_id，
// 且与客户端收到的响应头 traceparent 同链同 span。
func TestTraceEndToEndAccessLogCarriesIDs(t *testing.T) {
	enableTraceInMemory(t)

	savedHttpLog := config.Current().App.Log.HttpLog
	savedOnlyErr := config.Current().App.Log.HttpLogOnlyError
	savedLog := global.Log
	t.Cleanup(func() {
		config.Current().App.Log.HttpLog = savedHttpLog
		config.Current().App.Log.HttpLogOnlyError = savedOnlyErr
		global.Log = savedLog
	})

	var buf lockedBuffer
	config.Current().App.Log.HttpLog = true
	config.Current().App.Log.HttpLogOnlyError = false
	global.Log = slog.New(slog.NewJSONHandler(&buf, nil))

	r := newTraceProbeEngine()
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	resp, err := http.Get(srv.URL + "/probe")
	require.NoError(t, err)
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	// 关闭测试服务器确保服务端处理协程（含 HttpLogger 链解落日志）已完整退出
	srv.Close()

	tp := resp.Header.Get("traceparent")
	require.NotEmpty(t, tp, "客户端应实际收到 traceparent 响应头")
	parts := strings.Split(tp, "-")
	require.Len(t, parts, 4, "traceparent 形如 version-traceid-spanid-flags: %s", tp)

	raw := strings.TrimSpace(buf.String())
	require.NotEmpty(t, raw, "访问日志缓冲区不应为空")

	var entry map[string]any
	for _, line := range strings.Split(raw, "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			continue
		}
		if msg, ok := m["msg"].(string); ok && strings.Contains(msg, "[GET] /probe") {
			entry = m
			break
		}
	}
	require.NotNil(t, entry, "访问日志应含 [GET] /probe 记录: %s", raw)
	assert.Equal(t, parts[1], entry["trace_id"], "访问日志 trace_id 应与响应头 traceparent 一致")
	assert.Equal(t, parts[2], entry["span_id"], "访问日志 span_id 应与响应头 traceparent 一致")
}

// TestTraceDisabledLogHasNoTraceFields 内存态 Enabled=false：同请求日志行
// 不带 trace_id 键、响应头无 traceparent（现状一致性——trace 关闭零副作用）。
func TestTraceDisabledLogHasNoTraceFields(t *testing.T) {
	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}
	config.Current().App.Trace = config.Trace{}
	telemetry.Reset() // 保险复位（前序同进程用例 Init 的残留）
	t.Cleanup(telemetry.Reset)

	logDir, d0 := replaceDefaultLogger(t)
	r := newTraceProbeEngine()

	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	resp, err := http.Get(srv.URL + "/probe")
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()

	assert.Empty(t, resp.Header.Get("traceparent"), "trace 关闭时不应回写响应头")
	hit := readHitLine(t, logFileCandidates(logDir, d0))
	assert.NotContains(t, hit, "trace_id", "trace 关闭时日志行不应带 trace_id 键")
	assert.NotContains(t, hit, "span_id", "trace 关闭时日志行不应带 span_id 键")
}

// TestTraceMQRedisProducerMessageCarriesTraceparent MQ 传播冒烟（redis）：
// 生产侧带 span ctx 经 pkg redis 引擎生产——traceparent 注入进 JSON payload
// （LPush 原文），且与生产侧同链（TraceID 一致、SpanID 为生产者子 span）；
// 消费侧提取契约经公共 propagator 还原同一 TraceID（消费 span 可挂链）。
// redis 不可达时环境门控跳过（参照 mqhelper 测试先例）。
func TestTraceMQRedisProducerMessageCarriesTraceparent(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy tier：cache/redis 集成用例，-short 单测档跳过")
	}
	enableTraceInMemory(t)

	// MQ 原生地址优先；本地精简配置常缺 [consumer.redis]，回退 [data.redis]
	//（冒烟只需任一可达实例，队列键有 trace-smoke 前缀不与业务键冲突）
	addr := config.Current().Consumer.Redis.Addr
	if addr == "" {
		addr = config.Current().Data.Redis.Addr
	}
	require.NotEmpty(t, addr, "[consumer.redis]/[data.redis] 至少一处应配置地址")

	client := redis.NewClient(&redis.Options{Addr: addr, DialTimeout: time.Second})
	if err := client.Ping(context.Background()).Err(); err != nil {
		t.Skipf("redis 不可达（%s），环境门控跳过 MQ 冒烟: %v", addr, err)
	}
	t.Cleanup(func() { _ = client.Close() })

	ctx, span := pkgtelemetry.Tracer("mq-smoke").Start(context.Background(), "mq-parent")
	defer span.End()

	queue := fmt.Sprintf("trace-smoke:%d", time.Now().UnixNano())
	t.Cleanup(func() { _ = client.Del(context.Background(), "queue:"+queue).Err() })

	producer, err := mqredis.NewProducer(mqredis.ProducerConfig{Addr: addr})
	if err != nil {
		t.Fatalf("构造生产者失败: %v", err)
	}
	require.NoError(t, producer.Start(context.Background()), "redis producer 应启动成功")
	t.Cleanup(func() { _ = producer.Shutdown(context.Background()) })

	require.NoError(t, producer.Produce(ctx, queue, []byte(`{"k":"v"}`)), "生产应成功")

	// 取回队列原文：JSON payload 内嵌 traceparent 字段（redis 传播口径）
	raw, err := client.LPop(context.Background(), "queue:"+queue).Result()
	require.NoError(t, err, "队列消息应可取回")
	var body map[string]any
	require.NoError(t, json.Unmarshal([]byte(raw), &body), "消息应为 JSON: %s", raw)
	tp, ok := body["traceparent"].(string)
	require.True(t, ok, "JSON 消息应含 traceparent 字段: %s", raw)

	parts := strings.Split(tp, "-")
	require.Len(t, parts, 4, "消息内 traceparent 应 4 段: %s", tp)
	assert.Equal(t, span.SpanContext().TraceID().String(), parts[1],
		"消息 traceparent 应与生产侧 span 同链（同 TraceID）")
	assert.NotEqual(t, span.SpanContext().SpanID().String(), parts[2],
		"消息内应为生产者子 span（新 SpanID），非透传父 span")

	// 消费侧提取契约：propagator 从消息字段还原出同链上下文
	carrier := propagation.MapCarrier{}
	carrier.Set("traceparent", tp)
	consumed := trace.SpanContextFromContext(
		otel.GetTextMapPropagator().Extract(context.Background(), carrier))
	assert.True(t, consumed.IsValid(), "提取的 SpanContext 应有效")
	assert.Equal(t, span.SpanContext().TraceID().String(), consumed.TraceID().String(),
		"消费侧提取应接续同一 TraceID")
}

// TestTraceMQRedisProduceSmoke MQ 传播冒烟（redis，经平台装配路径）：生产侧带
// span ctx 经 mqhelper.GetProducer 生产（本测试二进制不链接 queuer 的
// engines.go init，故自注册 "redis" 生产工厂，形态参照 mqhelper 的
// TestRedisProduceSmoke）——LPush 原文 JSON payload 内嵌非空 traceparent
// （mq-redis 生产 envelope 的 trace 标识字段：W3C TraceContext 注入，非
// trace_id/span_id 平铺键），且与生产侧同链（同 TraceID）。miniredis 真链路，
// 无环境依赖不门控。
func TestTraceMQRedisProduceSmoke(t *testing.T) {
	enableTraceInMemory(t)

	mr := miniredis.RunT(t)

	mqhelper.RegisterProducer("redis", func() (mq.IProducer, error) {
		pc := config.Current().Producer.Redis
		return mqredis.NewProducer(mqredis.ProducerConfig{Addr: pc.Addr, Password: pc.Password, DB: pc.DB})
	})
	t.Cleanup(func() { mqhelper.UnregisterProducerForTest("redis") }) // 复跑重注册即 panic 的防线

	savedEngine := config.Current().Producer.Engine
	savedAddr := config.Current().Producer.Redis.Addr
	config.Current().Producer.Engine = "redis"
	config.Current().Producer.Redis.Addr = mr.Addr()
	t.Cleanup(func() {
		config.Current().Producer.Engine = savedEngine
		config.Current().Producer.Redis.Addr = savedAddr
	})
	// 生产者单例生命周期收口（幂等；LIFO：先于 miniredis 关闭执行）
	t.Cleanup(func() { _ = mqhelper.ShutdownProducer(context.Background()) })

	ctx, span := pkgtelemetry.Tracer("mq-smoke").Start(context.Background(), "redis-parent")
	defer span.End()

	pusher, err := mqhelper.GetProducer()
	require.NoError(t, err, "redis producer 应懒构造成功（miniredis 可达）")
	require.NoError(t, pusher.Produce(ctx, "trace-smoke-topic", []byte(`{"k":"v"}`)), "生产应成功")

	// 取回队列原文：JSON payload 内嵌 traceparent 字段（redis 传播口径；
	// 消息须为合法 JSON——InjectTraceContext 仅对 JSON 消息注入）
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer func() { _ = client.Close() }()
	raw, err := client.LPop(context.Background(), "queue:trace-smoke-topic").Result()
	require.NoError(t, err, "队列消息应可取回")
	var body map[string]any
	require.NoError(t, json.Unmarshal([]byte(raw), &body), "消息应为 JSON: %s", raw)
	tp, ok := body["traceparent"].(string)
	require.True(t, ok, "JSON 消息应含 traceparent 字段: %s", raw)
	require.NotEmpty(t, tp, "traceparent 应非空（trace 开启时生产侧注入）")

	parts := strings.Split(tp, "-")
	require.Len(t, parts, 4, "traceparent 形如 version-traceid-spanid-flags: %s", tp)
	assert.Equal(t, span.SpanContext().TraceID().String(), parts[1],
		"消息 traceparent 应与生产侧 span 同链（同 TraceID）")
}
