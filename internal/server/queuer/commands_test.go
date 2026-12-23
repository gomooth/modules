package queuer

import (
	"context"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gomooth/locker"
	"github.com/gomooth/mq"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/mqhelper"
	"server-api/internal/registry"
	"server-api/internal/store/failedstore"
	"server-api/testhelper"
)

// replayRecorder 记录假生产者的 Produce 调用（断言 replay 投回的总线与目标）。
type replayRecorder struct {
	mu     chan struct{}
	engine string
	calls  atomic.Int32
	dest   atomic.Value // string
	body   atomic.Value // []byte
}

func (r *replayRecorder) producer() mq.IProducer {
	return &replayProducer{rec: r}
}

type replayProducer struct{ rec *replayRecorder }

func (p *replayProducer) Start(ctx context.Context) error    { return nil }
func (p *replayProducer) Shutdown(ctx context.Context) error { return nil }
func (p *replayProducer) Produce(ctx context.Context, dest string, message []byte, _ ...mq.ProduceOption) error {
	p.rec.calls.Add(1)
	p.rec.dest.Store(dest)
	p.rec.body.Store(message)
	return nil
}
func (p *replayProducer) ProduceBatch(ctx context.Context, dest string, messages [][]byte, _ ...mq.ProduceOption) error {
	for _, m := range messages {
		if err := p.Produce(ctx, dest, m); err != nil {
			return err
		}
	}
	return nil
}

// TestReplayListenerUsesConsumerEngine replay 的生产者按
// [consumer].engine 构造（消费方在哪条总线就投回哪条），与 [producer].engine 独立。
func TestReplayListenerUsesConsumerEngine(t *testing.T) {
	// fresh-clone sqlite 开箱形态 locker 未启用：replay 走分布式锁
	// （组件未启用报错是生产语义），该形态 skip
	if !config.Current().Data.Locker.Enabled {
		t.Skip("locker 未启用（sqlite 开箱形态）——replay 需分布式锁")
	}
	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	require.NoError(t, testhelper.MigrateTablesForTest(db, failedstore.MigrateTables()))
	t.Cleanup(func() { db.Exec("DELETE FROM failed_listeners WHERE topic = 'fl-replay-test'") })

	// 假生产者挂在「消费引擎」名下（而非业务 engine）
	t.Cleanup(func() { unregisterProducerForQueuerTest("fl-replay-bus") })
	rec := &replayRecorder{engine: "fl-replay-bus", mu: make(chan struct{}, 1)}
	mqhelper.RegisterProducer("fl-replay-bus", func() (mq.IProducer, error) {
		return rec.producer(), nil
	})

	savedEngine := config.Current().Consumer.Engine
	config.Current().Consumer.Engine = "fl-replay-bus"
	t.Cleanup(func() { config.Current().Consumer.Engine = savedEngine })

	// 业务 engine 指向另一条总线（未注册——若 replay 误用即报错）
	savedPEngine := config.Current().Producer.Engine
	config.Current().Producer.Engine = "business-bus"
	t.Cleanup(func() { config.Current().Producer.Engine = savedPEngine })

	ctx := context.Background()
	require.NoError(t, failedstore.SaveListenerFailure(ctx, db, failedstore.ListenerFailure{
		Group: "fl-replay-group", Topic: "fl-replay-test", Msg: "replay-body", Reason: "boom",
	}))
	recs, _, err := failedstore.ListFailures(ctx, db, "listeners", 0, 50)
	require.NoError(t, err)
	var id uint64
	for _, r := range recs {
		if r.Topic == "fl-replay-test" {
			id = r.ID
		}
	}
	require.NotZero(t, id)

	require.NoError(t, runReplay(ctx, map[string]string{
		"target": "listeners", "id": itoa(id),
	}))

	assert.Equal(t, int32(1), rec.calls.Load(), "replay 应经消费引擎的生产者投递")
	assert.Equal(t, "fl-replay-test", rec.dest.Load(), "投回原 topic")
	assert.Equal(t, []byte("replay-body"), rec.body.Load(), "投原始 Msg")
}

// TestReplayJobTriggersByName job 重放：按 JobName 取当前 Run 闭包重触发一次。
func TestReplayJobTriggersByName(t *testing.T) {
	// fresh-clone sqlite 开箱形态 locker 未启用：replay 走分布式锁
	// （组件未启用报错是生产语义），该形态 skip
	if !config.Current().Data.Locker.Enabled {
		t.Skip("locker 未启用（sqlite 开箱形态）——replay 需分布式锁")
	}
	// registry 表复位：复跑第二迭代 job 注册被查重 skip、Run 闭包
	// 滞留第一迭代计数器——断言自己迭代的计数恒 0
	t.Cleanup(registry.ResetForTest)
	var fired atomic.Int32
	registry.RegisterJob(registry.Job{
		Name: "fl-replay-job",
		Spec: "*/10 * * * *",
		Run: func(ctx context.Context) error {
			fired.Add(1)
			return nil
		},
	})

	require.NoError(t, runReplay(context.Background(), map[string]string{
		"target": "jobs", "name": "fl-replay-job",
	}))
	assert.Equal(t, int32(1), fired.Load(), "job Run 应被重触发")

	// 不存在的 job 名报错
	require.Error(t, runReplay(context.Background(), map[string]string{"target": "jobs", "name": "nope-job"}))
}

// TestRunMarkAndListBasic mark 后 list 不再出现（薄层命令走通）。
func TestRunMarkAndListBasic(t *testing.T) {
	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	t.Cleanup(func() { db.Exec("DELETE FROM failed_listeners WHERE topic = 'fl-mark-test'") })

	ctx := context.Background()
	require.NoError(t, failedstore.SaveListenerFailure(ctx, db, failedstore.ListenerFailure{
		Group: "g", Topic: "fl-mark-test", Msg: "m", Reason: "r",
	}))
	recs, _, err := failedstore.ListFailures(ctx, db, "listeners", 0, 50)
	require.NoError(t, err)
	var id uint64
	for _, r := range recs {
		if r.Topic == "fl-mark-test" {
			id = r.ID
		}
	}
	require.NotZero(t, id)

	require.NoError(t, runMark(ctx, map[string]string{"target": "listeners", "id": itoa(id), "compensated": "true"}))
	require.NoError(t, runList(ctx, map[string]string{"target": "listeners"}))
}

// unregisterProducerForQueuerTest 测试清理（mqhelper 私有，经引擎测试助手文件的同包函数？——
// mqhelper 是另一包；这里经注册表清理需要 mqhelper 提供——改用唯一引擎名避免跨测试冲突）。
// unregisterProducerForQueuerTest 生产者精准反注册（历史空占位——
// 复跑第二迭代重复注册即 panic；只删指定名，包 init 的 redis 工厂
// 是进程级共享资产不受影响）。
func unregisterProducerForQueuerTest(name string) {
	mqhelper.UnregisterProducerForTest(name)
}

// itoa 简化 strconv 包装。
func itoa(v uint64) string {
	return strconv.FormatUint(v, 10)
}

// TestReplayListenerRealProducer C-1 回归：真实 redis 生产者经 replay 全链路
// （EngineProducer→Start→Produce 落队列——Start 缺失即败）。
func TestReplayListenerRealProducer(t *testing.T) {
	// fresh-clone sqlite 开箱形态 locker 未启用：replay 走分布式锁
	// （组件未启用报错是生产语义），该形态 skip（本测试自起 miniredis
	// 但 locker 仍读全局配置组件开关）
	if !config.Current().Data.Locker.Enabled {
		t.Skip("locker 未启用（sqlite 开箱形态）——replay 需分布式锁")
	}
	mr := miniredis.RunT(t)

	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	t.Cleanup(func() { db.Exec("DELETE FROM failed_listeners WHERE topic = 'fl-real-replay'") })

	savedCE := config.Current().Consumer.Engine
	savedAddr := config.Current().Producer.Redis.Addr
	config.Current().Consumer.Engine = "redis"
	config.Current().Producer.Redis.Addr = mr.Addr()
	t.Cleanup(func() {
		config.Current().Consumer.Engine = savedCE
		config.Current().Producer.Redis.Addr = savedAddr
	})

	ctx := context.Background()
	require.NoError(t, failedstore.SaveListenerFailure(ctx, db, failedstore.ListenerFailure{
		Group: "g", Topic: "fl-real-replay", Msg: "real-body", Reason: "boom",
	}))
	recs, _, err := failedstore.ListFailures(ctx, db, "listeners", 0, 50)
	require.NoError(t, err)
	var id uint64
	for _, r := range recs {
		if r.Topic == "fl-real-replay" {
			id = r.ID
		}
	}
	require.NotZero(t, id)

	require.NoError(t, runReplay(ctx, map[string]string{"target": "listeners", "id": strconv.FormatUint(id, 10)}))

	// 校验客户端读配置库号（生产工厂遵守 [producer.redis].db，见 engines_test.go）
	client := goredis.NewClient(&goredis.Options{
		Addr: mr.Addr(),
		DB:   config.Current().Producer.Redis.DB,
	})
	defer func() { _ = client.Close() }()
	n, err := client.LLen(ctx, "queue:fl-real-replay").Result()
	require.NoError(t, err)
	assert.Equal(t, int64(1), n, "replay 应经真实生产者投回原 topic")
}

// TestRunMarkJobs job 失败记录 mark 通道：mark 后 list 不再出现、
// compensated 落库；不存在 id 幂等不报错（对齐 listener 侧）。
func TestRunMarkJobs(t *testing.T) {
	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	t.Cleanup(func() { db.Exec("DELETE FROM failed_jobs WHERE job_name = 'fl-mark-job'") })

	ctx := context.Background()
	require.NoError(t, failedstore.SaveJobFailure(ctx, db, failedstore.JobFailure{
		Name: "fl-mark-job", Args: "[]", Payload: "{}", Errors: "boom",
	}))
	recs, _, err := failedstore.ListFailures(ctx, db, "jobs", 0, 50)
	require.NoError(t, err)
	var id uint64
	for _, r := range recs {
		if r.Name == "fl-mark-job" {
			id = r.ID
		}
	}
	require.NotZero(t, id)

	require.NoError(t, runMark(ctx, map[string]string{"target": "jobs", "id": itoa(id), "compensated": "true"}))

	recs2, _, err := failedstore.ListFailures(ctx, db, "jobs", 0, 50)
	require.NoError(t, err)
	for _, r := range recs2 {
		assert.NotEqual(t, id, r.ID, "已 mark 的 job 失败记录不应再出现")
	}
	var comp bool
	require.NoError(t, db.Raw("SELECT compensated FROM failed_jobs WHERE id = ?", id).Scan(&comp).Error)
	assert.True(t, comp, "compensated=true 应落库")
	require.NoError(t, failedstore.MarkJobHandled(ctx, db, 999999, false), "不存在 id 应幂等不报错")
}

// TestReplayListenerUsesRecordedEngine 重放应优先按失败记录的来源引擎投递，
// 即使当下 [consumer].engine 已切到另一条总线也不投错。
func TestReplayListenerUsesRecordedEngine(t *testing.T) {
	db := failedListenersDB(t, "fl-recorded-test")

	savedLocker := replayLockerFn
	replayLockerFn = func() (locker.ILocker, error) { return passthroughLocker{}, nil }
	t.Cleanup(func() { replayLockerFn = savedLocker })

	t.Cleanup(func() { unregisterProducerForQueuerTest("fl-recorded-bus") })
	rec := &replayRecorder{engine: "fl-recorded-bus", mu: make(chan struct{}, 1)}
	mqhelper.RegisterProducer("fl-recorded-bus", func() (mq.IProducer, error) {
		return rec.producer(), nil
	})

	t.Cleanup(func() { unregisterProducerForQueuerTest("fl-config-bus") })
	other := &replayRecorder{engine: "fl-config-bus", mu: make(chan struct{}, 1)}
	mqhelper.RegisterProducer("fl-config-bus", func() (mq.IProducer, error) {
		return other.producer(), nil
	})

	savedEngine := config.Current().Consumer.Engine
	config.Current().Consumer.Engine = "fl-config-bus"
	t.Cleanup(func() { config.Current().Consumer.Engine = savedEngine })

	ctx := context.Background()
	require.NoError(t, failedstore.SaveListenerFailure(ctx, db, failedstore.ListenerFailure{
		Engine: "fl-recorded-bus", Group: "g", Topic: "fl-recorded-test", Msg: "recorded-body", Reason: "boom",
	}))
	recs, _, err := failedstore.ListFailures(ctx, db, "listeners", 0, 50)
	require.NoError(t, err)
	var id uint64
	for _, r := range recs {
		if r.Topic == "fl-recorded-test" {
			id = r.ID
		}
	}
	require.NotZero(t, id)

	require.NoError(t, runReplay(ctx, map[string]string{
		"target": "listeners", "id": itoa(id),
	}))

	assert.Equal(t, int32(1), rec.calls.Load(), "重放应使用记录的来源引擎")
	assert.Equal(t, int32(0), other.calls.Load(), "不应使用当下配置的消费引擎")
	assert.Equal(t, []byte("recorded-body"), rec.body.Load(), "投原始 Msg")
}
