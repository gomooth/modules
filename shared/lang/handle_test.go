// Package lang 内部测试：验证 langHandle 的链路传播（trace 挂链路清理后）。
// v0.4.0 契约下 langHandle 收请求 ctx——语言缓存查询（redis get）的 span
// 以请求 span 为父，错误翻译挂请求链路。
package lang

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/eko/gocache/lib/v4/store"
	"github.com/gin-gonic/gin"
	pkgtelemetry "github.com/gomooth/framework/telemetry"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	"github.com/redis/go-redis/v9"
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
	"golang.org/x/text/language"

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

// TestLangHandlePropagatesSpan 请求 ctx 传入 langHandle 后，语言缓存查询
// （redis get，无值返空串无妨）的 span 以请求 span 为父。
func TestLangHandlePropagatesSpan(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy tier：cache/redis 集成用例，-short 单测档跳过")
	}
	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}
	// fresh-clone sqlite 开箱形态 cache 未启用：词条缓存走 Cache 组件
	//（组件未启用是生产语义），该形态 skip
	if !config.Current().Data.Cache.Enabled {
		t.Skip("cache 未启用（sqlite 开箱形态）——本用例需词条缓存")
	}
	recorder := setupRecorder(t)

	config.Current().App.Trace = config.Trace{Enabled: true, RedisSpan: true}
	if err := global.InitDataBase(); err != nil {
		// 同进程先跑的用例（或 -count=2 的第二迭代）已注册全局单例
		// （DB/Cache 已就绪）——重复注册非错误
		if !errors.Is(err, database.ErrDuplicateRegistration) {
			t.Fatalf("InitDataBase 失败: %v", err)
		}
	}

	ctx, reqSpan := pkgtelemetry.Tracer("http").Start(context.Background(), "fake-request")
	defer reqSpan.End()

	msg := langHandle()(ctx, 999999, language.Chinese) // 冷 code：与其他用例的 seed 隔离
	assert.Empty(t, msg, "redis 无值应返回空串（断言主体是 span 传播）")

	var redisSpan sdktrace.ReadOnlySpan
	found := false
	for _, s := range recorder.Ended() {
		if s.Name() == "redis get" {
			found, redisSpan = true, s
		}
	}
	require.True(t, found, "应存在 redis get span")
	assert.Equal(t,
		reqSpan.SpanContext().SpanID(),
		redisSpan.Parent().SpanID(),
		"缓存查询 span 的父应为请求 span",
	)
}

// TestLangHandleConcurrentDistinctCodes singleflight 合并键必须含 (lang,
// code)——并发不同 code 的查询各自取值（固定键会把首个请求的返回值发给
// 所有 waiter：错误文案串号，reviewer 发现的既有 bug）。
func TestLangHandleConcurrentDistinctCodes(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy tier：cache/redis 集成用例，-short 单测档跳过")
	}
	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}
	// fresh-clone sqlite 开箱形态 cache 未启用：词条缓存走 Cache 组件
	//（组件未启用是生产语义），该形态 skip
	if !config.Current().Data.Cache.Enabled {
		t.Skip("cache 未启用（sqlite 开箱形态）——本用例需词条缓存")
	}
	config.Current().App.Trace = config.Trace{Enabled: false}

	if err := global.InitDataBase(); err != nil {
		if !errors.Is(err, database.ErrDuplicateRegistration) {
			t.Fatalf("InitDataBase 失败: %v", err)
		}
	}

	// seed 两个词条 key（zh:10001 / zh:10002）——幂等
	cacheManager, err := global.StringCacheManager()
	require.NoError(t, err)
	_ = cacheManager.Set(context.Background(), "lang:zh-CN:10001", "msg-a")
	_ = cacheManager.Set(context.Background(), "lang:zh-CN:10002", "msg-b")
	// 种的键测试后清理：共享 Redis 里永不过期的残留键会误导排查
	// （生产请求经 Matcher 归一查 zh-CN 键，lang:zh:* 残留查不到但脏）
	t.Cleanup(func() {
		_ = cacheManager.Delete(context.Background(), "lang:zh-CN:10001")
		_ = cacheManager.Delete(context.Background(), "lang:zh-CN:10002")
	})

	fn := langHandle()

	// 并发两个不同 code：singleflight 窗口内固定键会让 B 拿到 A 的返回值
	var gotA, gotB string
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		gotA = fn(context.Background(), 10001, language.MustParse("zh-CN"))
	}()
	go func() {
		defer wg.Done()
		<-start
		gotB = fn(context.Background(), 10002, language.MustParse("zh-CN"))
	}()
	close(start)
	wg.Wait()

	assert.Equal(t, "msg-a", gotA, "code 10001 应取回自己的文案")
	assert.Equal(t, "msg-b", gotB, "code 10002 应取回自己的文案（不串号）")
}

// probeRedisClient 构造只读 TTL 探针 client（与 cache 同库同实例参数，
// 直读键的剩余生存时间——gocache 抽象不暴露 TTL）。
func probeRedisClient(t *testing.T) *redis.Client {
	t.Helper()
	cnf := config.Current().Data.Cache.Redis
	client := redis.NewClient(&redis.Options{Addr: cnf.Addr, Password: cnf.Password, DB: cnf.DB})
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// TestLangInitSetsTTL 预热写入的词条键必须带长 TTL（30 天档）而非永不过期：
// 孤儿键（权威源已删、Invalidate 清不到的裸键）靠 TTL 自然死，这是键
// 卫生机制的前提。断言写入侧键（tag 来自文件名解析 zh-CN，非请求侧 zh）。
func TestLangInitSetsTTL(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy tier：cache/redis 集成用例，-short 单测档跳过")
	}
	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}
	// fresh-clone sqlite 开箱形态 cache 未启用：词条缓存走 Cache 组件
	//（组件未启用是生产语义），该形态 skip
	if !config.Current().Data.Cache.Enabled {
		t.Skip("cache 未启用（sqlite 开箱形态）——本用例需词条缓存")
	}
	config.Current().App.Trace = config.Trace{Enabled: false}
	if err := global.InitDataBase(); err != nil {
		// 同进程先跑的用例已注册全局单例（DB/Cache 已就绪）——重复注册非错误
		if !errors.Is(err, database.ErrDuplicateRegistration) {
			t.Fatalf("InitDataBase 失败: %v", err)
		}
	}

	require.NoError(t, Init(context.Background()))

	probe := probeRedisClient(t)
	ttl := probe.TTL(context.Background(), "lang:zh-CN:10001").Val()
	assert.Greater(t, ttl, time.Hour, "预热写入的词条键应带长 TTL（30 天档），不得永不过期")
}

// TestLangHandleRenewsTTL 读命中即续期（滑动过期）：临近过期的键被读一次
// 就重置回长 TTL——活键保活、孤儿键（无人读）TTL 后自然死。返回值与
// 续期解耦：命中文案原样返回。
func TestLangHandleRenewsTTL(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy tier：cache/redis 集成用例，-short 单测档跳过")
	}
	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}
	// fresh-clone sqlite 开箱形态 cache 未启用：词条缓存走 Cache 组件
	//（组件未启用是生产语义），该形态 skip
	if !config.Current().Data.Cache.Enabled {
		t.Skip("cache 未启用（sqlite 开箱形态）——本用例需词条缓存")
	}
	config.Current().App.Trace = config.Trace{Enabled: false}
	if err := global.InitDataBase(); err != nil {
		// 同进程先跑的用例已注册全局单例（DB/Cache 已就绪）——重复注册非错误
		if !errors.Is(err, database.ErrDuplicateRegistration) {
			t.Fatalf("InitDataBase 失败: %v", err)
		}
	}

	cacheManager, err := global.StringCacheManager()
	require.NoError(t, err)
	ctx := context.Background()
	key := getMsgKey(language.MustParse("zh-CN"), 998001) // 冷码：写入侧精确形态（归一后查询走同形态键空间）
	require.NoError(t, cacheManager.Set(ctx, key, "续期验证",
		store.WithTags([]string{"lang", "zh-CN"}),
		store.WithExpiration(2*time.Second))) // 模拟临近过期（2s 种子：Set 与探针间卡顿不致种子先过期）
	t.Cleanup(func() { _ = cacheManager.Delete(ctx, key) })

	probe := probeRedisClient(t)
	before := probe.TTL(ctx, key).Val()
	assert.Less(t, before, 3*time.Second, "前置：种子键 TTL 应临近过期")

	msg := langHandle()(ctx, 998001, language.MustParse("zh-CN"))
	assert.Equal(t, "续期验证", msg, "命中取值不受续期影响")

	after := probe.TTL(ctx, key).Val()
	assert.Greater(t, after, time.Hour, "读命中应把键续期回长 TTL")
}

// TestLangHandleNormalizesTag 入口 tag 归一：零值/und 兜底到 Chinese、
// 非 supported 精确形态（zh 无 region）经 matcher 归一到写入侧形态
// （zh-CN）——两条查询链路（restful 闭包与 Content）的默认行为因此
// 一致，且 singleflight 键按归一后 tag 合并（同码异形态共取一次）。
func TestLangHandleNormalizesTag(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy tier：cache/redis 集成用例，-short 单测档跳过")
	}
	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}
	// fresh-clone sqlite 开箱形态 cache 未启用：词条缓存走 Cache 组件
	//（组件未启用是生产语义），该形态 skip
	if !config.Current().Data.Cache.Enabled {
		t.Skip("cache 未启用（sqlite 开箱形态）——本用例需词条缓存")
	}
	config.Current().App.Trace = config.Trace{Enabled: false}
	if err := global.InitDataBase(); err != nil {
		if !errors.Is(err, database.ErrDuplicateRegistration) {
			t.Fatalf("InitDataBase 失败: %v", err)
		}
	}

	cacheManager, err := global.StringCacheManager()
	require.NoError(t, err)
	ctx := context.Background()

	// 显式设置 supported（模拟 Init 后写入侧形态集合；matcher 归一依赖它）
	saved := supportedLanguages
	supportedLanguages = []language.Tag{language.MustParse("zh-CN"), language.MustParse("en-US")}
	t.Cleanup(func() { supportedLanguages = saved })

	// 种子键用写入侧精确形态 zh-CN（与 langs 文件名解析一致）
	key := getMsgKey(language.MustParse("zh-CN"), 998001)
	require.NoError(t, cacheManager.Set(ctx, key, "归一验证",
		store.WithTags([]string{"lang", "zh-CN"}),
		store.WithExpiration(30*time.Second)))
	t.Cleanup(func() { _ = cacheManager.Delete(ctx, key) })

	fn := langHandle()
	assert.Equal(t, "归一验证", fn(ctx, 998001, language.Und),
		"und（无语言头零值兜底）应归一到 zh-CN 键空间命中")
	assert.Equal(t, "归一验证", fn(ctx, 998001, language.Chinese),
		"zh（无 region 形态）应经 matcher 归一到 zh-CN 键空间命中")
}

// TestNormalizeTagPreInitSupportedEmpty supported 未初始化（Init 前直调）
// 时归一不得 panic、返回原值（防御：单测档/启动早期调用安全）。
func TestNormalizeTagPreInitSupportedEmpty(t *testing.T) {
	saved := supportedLanguages
	supportedLanguages = nil
	t.Cleanup(func() { supportedLanguages = saved })

	assert.Equal(t, language.Chinese, normalizeTag(language.Und),
		"supported 空时 und 仍兜底 Chinese（零依赖行为）")
	assert.Equal(t, language.English, normalizeTag(language.English),
		"supported 空时非零 tag 原样返回（无 matcher 可归一）")
}

// TestNormalizeTagCanonicalForm region-variant 输入必须归一到 supported
// 的干净形态：matcher.Match 的 best 会携带 region 偏好扩展（如
// zh-TW → zh-CN-u-rg-twzzzz），getMsgKey 若用扩展形态生成键必然 miss
// （写入侧只有 langs 文件名形态）——须以 Match 的索引回查 supported 原值。
func TestNormalizeTagCanonicalForm(t *testing.T) {
	saved := supportedLanguages
	supportedLanguages = []language.Tag{language.MustParse("zh-CN"), language.MustParse("en-US")}
	t.Cleanup(func() { supportedLanguages = saved })

	assert.Equal(t, "zh-CN", normalizeTag(language.MustParse("zh-TW")).String(),
		"zh-TW 应归一到干净 zh-CN（不得携带 u-rg 扩展形态）")
	assert.Equal(t, "en-US", normalizeTag(language.MustParse("en-GB")).String(),
		"en-GB 应归一到干净 en-US（不得携带 u-rg 扩展形态）")
}

// TestLangNewResponseTranslates i18n 响应装配（lang.NewResponse 共享权威，
// account helper 薄壳与跨模块消费方共用）：错误消息经 langHandle 翻译，
// Accept-Language 的 region-variant 形态（zh-TW）经归一命中干净键。
func TestLangNewResponseTranslates(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy tier：cache/redis 集成用例，-short 单测档跳过")
	}
	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}
	// fresh-clone sqlite 开箱形态 cache 未启用：词条缓存走 Cache 组件
	//（组件未启用是生产语义），该形态 skip
	if !config.Current().Data.Cache.Enabled {
		t.Skip("cache 未启用（sqlite 开箱形态）——本用例需词条缓存")
	}
	config.Current().App.Trace = config.Trace{Enabled: false}
	if err := global.InitDataBase(); err != nil {
		if !errors.Is(err, database.ErrDuplicateRegistration) {
			t.Fatalf("InitDataBase 失败: %v", err)
		}
	}

	cacheManager, err := global.StringCacheManager()
	require.NoError(t, err)
	saved := supportedLanguages
	supportedLanguages = []language.Tag{language.MustParse("zh-CN"), language.MustParse("en-US")}
	t.Cleanup(func() { supportedLanguages = saved })

	key := getMsgKey(language.MustParse("zh-CN"), 998001)
	require.NoError(t, cacheManager.Set(context.Background(), key, "翻譯驗證",
		store.WithTags([]string{"lang", "zh-CN"}), store.WithExpiration(30*time.Second)))
	t.Cleanup(func() { _ = cacheManager.Delete(context.Background(), key) })

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Language", "zh-TW")
	c.Request = req

	NewResponse(c, true).WithError(xerror.NewXCode(xcode.NewWithMessage(998001, "内建文案")))

	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, "翻譯驗證", body["message"],
		"i18n 响应错误应经归一翻译命中词条（zh-TW → zh-CN 干净键）")
}

// TestLangEntriesEndToEnd 真实词条值端到端：initForLocal 加载真实
// shared/lang/langs 与各模块 langs 文件入缓存，langHandle 按码取值——
// 「JSON 值拼写是否正确进缓存」此前只有手工冒烟背书（静态守护保证
// 键在、机制测试用直种冷码，均不触及真实文件值）。断言覆盖语义码
// 两语言与回退路由（zh-HK→zh-CN）。
func TestLangEntriesEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy tier：cache/redis 集成用例，-short 单测档跳过")
	}
	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}
	// fresh-clone sqlite 开箱形态 cache 未启用：词条缓存走 Cache 组件
	//（组件未启用是生产语义），该形态 skip
	if !config.Current().Data.Cache.Enabled {
		t.Skip("cache 未启用（sqlite 开箱形态）——本用例需词条缓存")
	}
	config.Current().App.Trace = config.Trace{Enabled: false}
	if err := global.InitDataBase(); err != nil {
		if !errors.Is(err, database.ErrDuplicateRegistration) {
			t.Fatalf("InitDataBase 失败: %v", err)
		}
	}

	cacheManager, err := global.StringCacheManager()
	require.NoError(t, err)

	saved := supportedLanguages
	supportedLanguages = nil
	t.Cleanup(func() { supportedLanguages = saved })

	require.NoError(t, initForLocal(context.Background(), cacheManager))

	fn := langHandle()
	assert.Equal(t, "Incorrect account or password",
		fn(context.Background(), 10100, language.MustParse("en-US")),
		"en-US 语义码 10100 应取真实词条值")
	assert.Equal(t, "请求数据错误或不存在",
		fn(context.Background(), 10001, language.MustParse("zh-CN")),
		"zh-CN 语义码 10001 应取真实词条值")
	// zh-HK 请求（无词条文件——两语言收敛后 zh-HK 数据清退）：matcher
	// 路由到最近支持语言 zh-CN，取 zh-CN 词条值
	assert.Equal(t, "必填参数未设置",
		fn(context.Background(), 11006, language.MustParse("zh-HK")),
		"zh-HK 请求应回退到 zh-CN 最近匹配词条（两语言收敛语义）")
}
