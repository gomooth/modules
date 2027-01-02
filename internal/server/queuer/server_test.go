package queuer

import (
	"context"
	"testing"

	"github.com/gomooth/mq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/mqhelper"
	"server-api/internal/registry"
	"server-api/testhelper"
)

// TestMain 统一初始化测试环境（失败闭环命令测试需 DB：SetupTestWithDB 超集形态）。
func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// TestRedisEngineWired redis 引擎默认接线（默认形态唯一引擎）。
// 构造不拨号，addr 仅 NewEngine 入参——空配置下给哨兵地址再查表构造。
func TestRedisEngineWired(t *testing.T) {
	saved := config.Current().Consumer.Redis.Addr
	config.Current().Consumer.Redis.Addr = "127.0.0.1:6379"
	t.Cleanup(func() { config.Current().Consumer.Redis.Addr = saved })

	svr, err := mqhelper.BuildEngine("redis")
	require.NoError(t, err, "redis 引擎应可构造（默认接线）")
	require.NotNil(t, svr)
}

// TestNonRedisEnginesNotWiredByDefault 默认引擎面收敛守护：非 redis 引擎
// 默认不接线。断言错误语义为「not registered」而非配置校验失败——注册与否
// 即 wiring 面，与引擎地址配置无关（防空 addrs/URL 下因构造校验报错而
// 假绿）。
func TestNonRedisEnginesNotWiredByDefault(t *testing.T) {
	for _, name := range []string{"kafka", "httpsqs", "rabbitmq"} {
		_, err := mqhelper.BuildEngine(name)
		require.Error(t, err, "默认形态非 redis 引擎不应接线：%s", name)
		assert.Contains(t, err.Error(), "not registered", "%s 应报未注册", name)
	}
}

// TestBuildEngineUnknown 非法引擎名启动报错语义保留。
func TestBuildEngineUnknown(t *testing.T) {
	_, err := mqhelper.BuildEngine("nope")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nope")
}

// TestFilterConsumersHttpsqs 引擎过滤含 httpsqs 登记项
// （registry 登记为本测试进程内全局态，仅影响本包测试）。
func TestFilterConsumersHttpsqs(t *testing.T) {
	registry.RegisterConsumer(registry.Consumer{
		Engine: "httpsqs",
		Topic:  "test-httpsqs-wired",
		Handle: func(ctx context.Context, topic string, payload []byte) error { return nil },
	})

	entries := filterConsumers("httpsqs")
	require.NotEmpty(t, entries, "httpsqs 引擎应能过滤出登记消费者")
	found := false
	for _, c := range entries {
		if c.Topic == "test-httpsqs-wired" {
			found = true
		}
	}
	assert.True(t, found, "登记的 httpsqs 消费者应出现在过滤结果")
}

// TestFilterConsumersByEngine 按引擎过滤：只启动匹配引擎的消费者项（自 c460b2c 恢复）。
func TestFilterConsumersByEngine(t *testing.T) {
	registry.RegisterConsumer(registry.Consumer{Engine: "redis", Topic: "q-redis"})
	registry.RegisterConsumer(registry.Consumer{Engine: "kafka", Topic: "q-kafka"})

	got := filterConsumers("redis")
	require.NotEmpty(t, got)
	for _, c := range got {
		assert.Equal(t, "redis", normalizeEngine(c.Engine))
	}

	assert.Empty(t, filterConsumers("httpsqs-x-none"))
}

// TestNormalizeEngine 引擎名归一：空值默认 redis，大小写不敏感（自 c460b2c 恢复）。
func TestNormalizeEngine(t *testing.T) {
	assert.Equal(t, "redis", normalizeEngine(""))
	assert.Equal(t, "redis", normalizeEngine("Redis"))
	assert.Equal(t, "kafka", normalizeEngine(" KAFKA "))
}

// TestStartRejectsUnknownEngine Start 集成路径上非法引擎值报错而非静默跳过
// （自 c460b2c 恢复；filter 先行曾令报错分支不可达）。
func TestStartRejectsUnknownEngine(t *testing.T) {
	saved := config.Current().Consumer.Engine
	config.Current().Consumer.Engine = "reids"
	t.Cleanup(func() { config.Current().Consumer.Engine = saved })

	svr := New(context.Background())
	err := svr.Start(context.Background())
	assert.Error(t, err, "非法引擎值应启动报错（不静默空转）")
}

// TestQueuerShutdownKeepsProducer 消费运行器关闭后生产者仍可用：
// 生产者关闭点在运行器全停之后（由平台统一收口），消费运行器不再提前关闭它。
func TestQueuerShutdownKeepsProducer(t *testing.T) {
	t.Cleanup(func() {
		mqhelper.UnregisterProducerForTest("test-keep")
		mqhelper.UnregisterEngineForTest("test-keep-engine")
		registry.ResetForTest()
	})
	mqhelper.RegisterProducer("test-keep", func() (mq.IProducer, error) {
		return &fakeReleaseProducer{}, nil
	})
	mqhelper.RegisterEngine("test-keep-engine", func() (mq.IConsumeServer, error) {
		return &fakeConsumeServerShell{}, nil
	})
	registry.RegisterConsumer(registry.Consumer{
		Engine: "test-keep-engine",
		Topic:  "test-keep-topic",
		Handle: func(ctx context.Context, topic string, payload []byte) error { return nil },
	})

	savedPE := config.Current().Producer.Engine
	savedCE := config.Current().Consumer.Engine
	config.Current().Producer.Engine = "test-keep"
	config.Current().Consumer.Engine = "test-keep-engine"
	t.Cleanup(func() {
		config.Current().Producer.Engine = savedPE
		config.Current().Consumer.Engine = savedCE
	})

	p, err := mqhelper.GetProducer()
	require.NoError(t, err)
	require.NotNil(t, p)

	svr := New(context.Background())
	require.NoError(t, svr.Start(context.Background()))
	require.NoError(t, svr.Shutdown(context.Background()))

	got, err := mqhelper.GetProducer()
	require.NoError(t, err, "消费运行器关闭后生产者应仍可用（关闭点在运行器全停之后）")
	assert.Same(t, p, got, "应仍是同一单例")
}

// fakeReleaseProducer 无状态假生产者（释放语义锚定）。
type fakeReleaseProducer struct{}

func (f *fakeReleaseProducer) Start(ctx context.Context) error    { return nil }
func (f *fakeReleaseProducer) Shutdown(ctx context.Context) error { return nil }
func (f *fakeReleaseProducer) Produce(ctx context.Context, dest string, message []byte, opts ...mq.ProduceOption) error {
	return nil
}
func (f *fakeReleaseProducer) ProduceBatch(ctx context.Context, dest string, messages [][]byte, opts ...mq.ProduceOption) error {
	return nil
}

// TestFilterConsumersRabbitmq rabbitmq 引擎过滤（自登记形态；registry 登记项
// 与 engines.go 默认接线面无关——过滤逻辑对任意引擎名生效）。
func TestFilterConsumersRabbitmq(t *testing.T) {
	registry.RegisterConsumer(registry.Consumer{
		Engine: "rabbitmq",
		Topic:  "test-rabbit-wired",
		Handle: func(ctx context.Context, topic string, payload []byte) error { return nil },
	})

	entries := filterConsumers("rabbitmq")
	require.NotEmpty(t, entries, "rabbitmq 引擎应能过滤出登记消费者")
}

// fakeConsumeServerShell IConsumeServer 空壳（skip 路径引擎壳）。
type fakeConsumeServerShell struct{}

func (f *fakeConsumeServerShell) Register(dest string, handler mq.IHandler, opts ...mq.RegisterOption) error {
	return nil
}
func (f *fakeConsumeServerShell) Start(ctx context.Context) error    { return nil }
func (f *fakeConsumeServerShell) Shutdown(ctx context.Context) error { return nil }
func (f *fakeConsumeServerShell) HealthCheck(ctx context.Context) error {
	return nil
}
func (f *fakeConsumeServerShell) Count() uint { return 0 }

// TestQueuerShutdownStopsConsumeEngine queuer 关闭时停止消费引擎（非 skip
// 路径：有本引擎消费者登记时，引擎 Shutdown 必须被调用收口——消费者连接
// 不得悬空）。
func TestQueuerShutdownStopsConsumeEngine(t *testing.T) {
	t.Cleanup(func() {
		mqhelper.UnregisterEngineForTest("test-stop-engine")
		registry.ResetForTest()
	})
	// 登记本引擎消费者（驱动 Start 走非 skip 路径：引擎构造+Register+Start）
	registry.RegisterConsumer(registry.Consumer{
		Engine: "test-stop-engine",
		Topic:  "test-stop-topic",
		Handle: func(ctx context.Context, topic string, payload []byte) error { return nil },
	})

	shell := &fakeShutdownRecorder{shutdownCalled: make(chan struct{}, 1)}
	mqhelper.RegisterEngine("test-stop-engine", func() (mq.IConsumeServer, error) {
		return shell, nil
	})

	savedCE := config.Current().Consumer.Engine
	config.Current().Consumer.Engine = "test-stop-engine"
	t.Cleanup(func() { config.Current().Consumer.Engine = savedCE })

	svr := New(context.Background())
	require.NoError(t, svr.Start(context.Background()), "有消费者登记时引擎应正常启动")
	require.NoError(t, svr.Shutdown(context.Background()))

	select {
	case <-shell.shutdownCalled:
		// 引擎 Shutdown 被调用（消费者连接收口在链上）
	default:
		t.Fatal("queuer 关闭应停止消费引擎（engine Shutdown 被调用）")
	}
}

// fakeShutdownRecorder 记录 Shutdown 调用的引擎壳（非 skip 路径）。
type fakeShutdownRecorder struct {
	shutdownCalled chan struct{}
}

func (f *fakeShutdownRecorder) Register(dest string, handler mq.IHandler, opts ...mq.RegisterOption) error {
	return nil
}
func (f *fakeShutdownRecorder) Start(ctx context.Context) error { return nil }
func (f *fakeShutdownRecorder) Shutdown(ctx context.Context) error {
	f.shutdownCalled <- struct{}{}
	return nil
}
func (f *fakeShutdownRecorder) HealthCheck(ctx context.Context) error {
	return nil
}
func (f *fakeShutdownRecorder) Count() uint { return 1 }

// recordingEngine 记录 Register 调用的消费者处理函数与选项。
type recordingEngine struct {
	fakeConsumeServerShell
	handlers []mq.IHandler
	opts     [][]mq.RegisterOption
}

func (r *recordingEngine) Register(dest string, handler mq.IHandler, opts ...mq.RegisterOption) error {
	r.handlers = append(r.handlers, handler)
	r.opts = append(r.opts, opts)
	return nil
}

// useEngine 复位 registry 并设置当前消费引擎名，测试结束后恢复。
func useEngine(t *testing.T, engine string) {
	t.Helper()
	registry.ResetForTest()
	t.Cleanup(registry.ResetForTest)
	saved := config.Current().Consumer.Engine
	config.Current().Consumer.Engine = engine
	t.Cleanup(func() { config.Current().Consumer.Engine = saved })
}

// fakeErrEngine Shutdown 返回预设错误的引擎替身。
type fakeErrEngine struct {
	fakeConsumeServerShell
}

func (f *fakeErrEngine) Shutdown(ctx context.Context) error { return assert.AnError }

func TestConsumerStartWritesNoRunStateFlag(t *testing.T) {
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用，跳过在线标记未写入断言")
	}
	t.Cleanup(func() { mqhelper.UnregisterEngineForTest(kafkaEngine) })
	useEngine(t, kafkaEngine)

	mqhelper.RegisterEngine(kafkaEngine, func() (mq.IConsumeServer, error) {
		return &fakeConsumeServerShell{}, nil
	})
	registry.RegisterConsumer(registry.Consumer{
		Engine: kafkaEngine,
		Topic:  "unit.kafka-topic",
		Group:  "unit-group",
		Handle: func(ctx context.Context, topic string, payload []byte) error { return nil },
	})

	ctx := context.Background()
	client, err := global.Redis().Get(global.RedisDefault)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Del(ctx, "serverRunningState:consumer:queuer").Err() })

	svr := New(ctx)
	require.NoError(t, svr.Start(ctx))
	t.Cleanup(func() { assert.NoError(t, svr.Shutdown(ctx)) })

	keys, err := client.Keys(ctx, "serverRunningState:*").Result()
	require.NoError(t, err)
	assert.Empty(t, keys, "消费运行器启动后不应写任何在线标记")
}

func TestQueuerShutdownReturnsEngineError(t *testing.T) {
	err := (&server{engine: kafkaEngine, svr: &fakeErrEngine{}}).Shutdown(context.Background())
	assert.ErrorIs(t, err, assert.AnError)
}

func TestKafkaConsumerGroupPassedThrough(t *testing.T) {
	t.Cleanup(func() { mqhelper.UnregisterEngineForTest(kafkaEngine) })
	useEngine(t, kafkaEngine)

	rec := &recordingEngine{}
	mqhelper.RegisterEngine(kafkaEngine, func() (mq.IConsumeServer, error) {
		return rec, nil
	})
	registry.RegisterConsumer(registry.Consumer{
		Engine: kafkaEngine,
		Topic:  "unit.kafka-topic",
		Group:  "unit-group",
		Handle: func(ctx context.Context, topic string, payload []byte) error { return nil },
	})

	ctx := context.Background()
	svr := New(ctx)
	require.NoError(t, svr.Start(ctx))
	t.Cleanup(func() { assert.NoError(t, svr.Shutdown(ctx)) })

	require.Len(t, rec.opts, 1)
	assert.Equal(t, "unit-group", mq.ApplyRegisterOptions(rec.opts[0]).Group)
}

func TestNonKafkaConsumerGroupNotPassed(t *testing.T) {
	const engine = "test-no-group-engine"
	t.Cleanup(func() { mqhelper.UnregisterEngineForTest(engine) })
	useEngine(t, engine)

	rec := &recordingEngine{}
	mqhelper.RegisterEngine(engine, func() (mq.IConsumeServer, error) {
		return rec, nil
	})
	registry.RegisterConsumer(registry.Consumer{
		Engine: engine,
		Topic:  "unit.no-group-topic",
		Group:  "unit-group",
		Handle: func(ctx context.Context, topic string, payload []byte) error { return nil },
	})

	ctx := context.Background()
	svr := New(ctx)
	require.NoError(t, svr.Start(ctx))
	t.Cleanup(func() { assert.NoError(t, svr.Shutdown(ctx)) })

	require.Len(t, rec.opts, 1)
	assert.Empty(t, rec.opts[0], "非 kafka 引擎不得透传消费组选项")
}

// TestQueuerStartValidatesHandlersBeforeBuildingEngine 消费者 Handle/Handler 二选一
// 校验须在构造引擎之前完成：存在非法登记项时不得建连或半注册。
func TestQueuerStartValidatesHandlersBeforeBuildingEngine(t *testing.T) {
	const engine = "test-validate-before-build"
	t.Cleanup(func() { mqhelper.UnregisterEngineForTest(engine) })
	useEngine(t, engine)

	built := 0
	mqhelper.RegisterEngine(engine, func() (mq.IConsumeServer, error) {
		built++
		return &recordingEngine{}, nil
	})
	registry.RegisterConsumer(registry.Consumer{
		Engine: engine,
		Topic:  "unit.valid-first",
		Handle: func(ctx context.Context, topic string, payload []byte) error { return nil },
	})
	registry.RegisterConsumer(registry.Consumer{
		Engine: engine,
		Topic:  "unit.invalid-second",
	})

	err := New(context.Background()).Start(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unit.invalid-second")
	assert.Zero(t, built, "参数校验失败时不应构造引擎")
}
