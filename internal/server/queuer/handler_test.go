package queuer

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gomooth/mq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/internal/mqhelper"
	"server-api/internal/registry"
	"server-api/internal/store/failedstore"
	"server-api/testhelper"
)

// fakeDeadLetter 同时实现 mq.IHandler 与 mq.DeadLetterHandler 的测试替身。
type fakeDeadLetter struct {
	handle       func(ctx context.Context, msg mq.Message) error
	onDeadLetter func(ctx context.Context, msg mq.Message, lastErr error) error
}

func (f *fakeDeadLetter) Handle(ctx context.Context, msg mq.Message) error {
	if f.handle != nil {
		return f.handle(ctx, msg)
	}
	return nil
}

func (f *fakeDeadLetter) OnDeadLetter(ctx context.Context, msg mq.Message, lastErr error) error {
	if f.onDeadLetter != nil {
		return f.onDeadLetter(ctx, msg, lastErr)
	}
	return nil
}

// failedListenersDB 取平台库、迁移失败表，按主题先清并在用例结束后再清。
func failedListenersDB(t *testing.T, topic string) *gorm.DB {
	t.Helper()
	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	require.NoError(t, testhelper.MigrateTablesForTest(db, failedstore.MigrateTables()))

	clean := func() {
		_ = db.Exec("DELETE FROM failed_listeners WHERE topic = ?", topic).Error
	}
	clean()
	t.Cleanup(clean)
	return db
}

// injectPlatformDB 替换平台库获取函数，测试结束后自动复位。
func injectPlatformDB(t *testing.T, fn func() (*gorm.DB, error)) {
	t.Helper()
	prev := platformDB
	platformDB = fn
	t.Cleanup(func() { platformDB = prev })
}

// shortenSettleBackoff 缩短落库重试退避窗口，测试结束后复位。
func shortenSettleBackoff(t *testing.T) {
	t.Helper()
	prevInit := settleRetryInitial
	prevMax := settleRetryMax
	settleRetryInitial = 5 * time.Millisecond
	settleRetryMax = 20 * time.Millisecond
	t.Cleanup(func() {
		settleRetryInitial = prevInit
		settleRetryMax = prevMax
	})
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// captureSlog 将默认 slog 与 global.Log 替换到内存缓冲并在用例结束后恢复，避免预期日志污染测试输出。
func captureSlog(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	prev := slog.Default()
	prevGlobal := global.Log
	l := slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	slog.SetDefault(l)
	global.Log = l
	t.Cleanup(func() {
		slog.SetDefault(prev)
		global.Log = prevGlobal
	})
	return buf
}

func TestRegisteredHandlerIsDeadLetterHandler(t *testing.T) {
	const engine = "test-dead-letter-engine"
	captureSlog(t)
	t.Cleanup(func() { mqhelper.UnregisterEngineForTest(engine) })
	useEngine(t, engine)

	rec := &recordingEngine{}
	mqhelper.RegisterEngine(engine, func() (mq.IConsumeServer, error) {
		return rec, nil
	})
	registry.RegisterConsumer(registry.Consumer{
		Engine: engine,
		Topic:  "unit.dl-topic",
		Handle: func(ctx context.Context, topic string, payload []byte) error { return nil },
	})

	ctx := context.Background()
	svr := New(ctx)
	require.NoError(t, svr.Start(ctx))
	require.NoError(t, svr.Shutdown(ctx))

	require.Len(t, rec.handlers, 1)
	_, ok := rec.handlers[0].(mq.DeadLetterHandler)
	assert.True(t, ok, "登记给引擎的处理器应实现 mq.DeadLetterHandler")
}

func TestStartRejectsAmbiguousHandlerFields(t *testing.T) {
	const engine = "test-ambiguous-engine"
	captureSlog(t)
	t.Cleanup(func() { mqhelper.UnregisterEngineForTest(engine) })
	useEngine(t, engine)

	mqhelper.RegisterEngine(engine, func() (mq.IConsumeServer, error) {
		return &recordingEngine{}, nil
	})

	cases := []struct {
		name  string
		entry registry.Consumer
	}{
		{
			name: "两者都填",
			entry: registry.Consumer{
				Engine:  engine,
				Topic:   "unit.both",
				Handle:  func(ctx context.Context, topic string, payload []byte) error { return nil },
				Handler: &fakeDeadLetter{},
			},
		},
		{
			name: "两者都空",
			entry: registry.Consumer{
				Engine: engine,
				Topic:  "unit.neither",
			},
		},
	}

	ctx := context.Background()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			registry.ResetForTest()
			registry.RegisterConsumer(tc.entry)

			err := New(ctx).Start(ctx)
			require.Error(t, err, "处理器登记不唯一应启动报错")
			assert.Contains(t, err.Error(), tc.entry.Topic)
		})
	}
}

func TestBridgeHandleUsesNormalizedForm(t *testing.T) {
	var gotTopic string
	var gotPayload []byte

	h := &consumerHandler{
		entry: registry.Consumer{
			Topic: "unit.norm-topic",
			Handle: func(ctx context.Context, topic string, payload []byte) error {
				gotTopic = topic
				gotPayload = payload
				return nil
			},
		},
	}

	err := h.Handle(context.Background(), mq.NewRedisMessage("unit.norm-topic", []byte("m1")))
	require.NoError(t, err)
	assert.Equal(t, "unit.norm-topic", gotTopic)
	assert.Equal(t, []byte("m1"), gotPayload)
}

func TestBridgeHandlePassesRawMessage(t *testing.T) {
	var got mq.Message
	h := &consumerHandler{
		entry: registry.Consumer{
			Topic: "unit.raw-topic",
			Handler: &fakeDeadLetter{
				handle: func(ctx context.Context, msg mq.Message) error {
					got = msg
					return nil
				},
			},
		},
	}

	err := h.Handle(context.Background(), mq.NewKafkaMessage("unit-group", "unit.raw-topic", []byte("m2")))
	require.NoError(t, err)
	assert.True(t, got.IsKafka())
	group, gerr := got.KafkaGroup()
	require.NoError(t, gerr)
	assert.Equal(t, "unit-group", group)
	assert.Equal(t, []byte("m2"), got.Data)
}

func TestOnDeadLetterSavesFailureAndSettles(t *testing.T) {
	const topic = "unit.dl-save"
	db := failedListenersDB(t, topic)
	captureSlog(t)

	ctx := context.Background()
	h := &consumerHandler{entry: registry.Consumer{Topic: topic}}
	err := h.OnDeadLetter(ctx, mq.NewRedisMessage(topic, []byte("m1")), errors.New("boom"))
	require.NoError(t, err)

	recs, _, err := failedstore.ListFailures(ctx, db, "listeners", 0, 500)
	require.NoError(t, err)

	var matched *failedstore.FailureRecord
	for i := range recs {
		if recs[i].Topic == topic {
			matched = &recs[i]
			break
		}
	}
	require.NotNil(t, matched, "落库后的失败记录应出现在未处理列表中")
	assert.Equal(t, "m1", matched.Msg)
	assert.True(t, strings.HasPrefix(matched.Reason, "boom"), "原因列应以错误消息开头，实际：%q", matched.Reason)
}

func TestOnDeadLetterRetriesSaveUntilSuccess(t *testing.T) {
	const topic = "unit.dl-retry"
	db := failedListenersDB(t, topic)
	shortenSettleBackoff(t)
	captureSlog(t)

	var calls atomic.Int32
	injectPlatformDB(t, func() (*gorm.DB, error) {
		if calls.Add(1) < 3 {
			return nil, errors.New("db temporarily unavailable")
		}
		return db, nil
	})

	ctx := context.Background()
	h := &consumerHandler{entry: registry.Consumer{Topic: topic}}
	start := time.Now()
	err := h.OnDeadLetter(ctx, mq.NewRedisMessage(topic, []byte("m1")), errors.New("boom"))
	elapsed := time.Since(start)

	require.NoError(t, err)
	assert.Equal(t, int32(3), calls.Load(), "落库应重试到成功为止")
	assert.GreaterOrEqual(t, elapsed, 15*time.Millisecond, "两次失败之间应按退避等待")

	var count int64
	require.NoError(t, db.Table("failed_listeners").Where("topic = ?", topic).Count(&count).Error)
	assert.Equal(t, int64(1), count)
}

func TestOnDeadLetterStopsRetryingWhenCancelled(t *testing.T) {
	const topic = "unit.dl-cancelled-retry"
	db := failedListenersDB(t, topic)
	shortenSettleBackoff(t)
	buf := captureSlog(t)

	ctx, cancel := context.WithCancel(context.Background())
	var calls atomic.Int32
	injectPlatformDB(t, func() (*gorm.DB, error) {
		calls.Add(1)
		cancel()
		return nil, errors.New("db down")
	})

	h := &consumerHandler{entry: registry.Consumer{Topic: topic}}
	err := h.OnDeadLetter(ctx, mq.NewRedisMessage(topic, []byte("m1")), errors.New("boom"))
	require.Error(t, err, "停机取消应体现为未安置")
	assert.ErrorIs(t, err, context.Canceled, "停机取消应体现为未安置")
	assert.Equal(t, int32(1), calls.Load(), "ctx 取消后不得再重试落库")
	assert.Contains(t, buf.String(), "aborted by shutdown", "停机取消应记录中止日志")
	assert.NotContains(t, buf.String(), "retrying", "ctx 已取消时不应输出 retrying 告警")

	var count int64
	require.NoError(t, db.Table("failed_listeners").Where("topic = ?", topic).Count(&count).Error)
	assert.Equal(t, int64(0), count)
}

func TestOnDeadLetterNilDBNotSuccess(t *testing.T) {
	shortenSettleBackoff(t)
	captureSlog(t)

	ctx, cancel := context.WithCancel(context.Background())
	injectPlatformDB(t, func() (*gorm.DB, error) {
		cancel()
		return nil, nil
	})

	h := &consumerHandler{entry: registry.Consumer{Topic: "unit.dl-nil-db"}}
	err := h.OnDeadLetter(ctx, mq.NewRedisMessage("unit.dl-nil-db", []byte("m1")), errors.New("boom"))
	require.Error(t, err)
	assert.ErrorIs(t, err, failedstore.ErrDBNil)
}

func TestOnDeadLetterUsesUncancelledCtx(t *testing.T) {
	const topic = "unit.dl-cancelled"
	db := failedListenersDB(t, topic)
	captureSlog(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	h := &consumerHandler{entry: registry.Consumer{Topic: topic}}
	err := h.OnDeadLetter(ctx, mq.NewRedisMessage(topic, []byte("m1")), errors.New("boom"))
	require.NoError(t, err, "已取消的 ctx 下安置仍应成功")

	var count int64
	require.NoError(t, db.Table("failed_listeners").Where("topic = ?", topic).Count(&count).Error)
	assert.Equal(t, int64(1), count)
}

func TestOnDeadLetterBusinessDeadLetterSuccessLeavesCompensatedTrace(t *testing.T) {
	const topic = "unit.dl-biz-ok"
	db := failedListenersDB(t, topic)
	captureSlog(t)

	lastErr := errors.New("boom")
	rawMsg := mq.NewKafkaMessage("unit-group", topic, []byte("m1"))

	var gotMsg mq.Message
	var gotErr error
	h := &consumerHandler{
		entry: registry.Consumer{
			Topic: topic,
			Handler: &fakeDeadLetter{
				onDeadLetter: func(ctx context.Context, msg mq.Message, err error) error {
					gotMsg = msg
					gotErr = err
					return nil
				},
			},
		},
	}

	ctx := context.Background()
	err := h.OnDeadLetter(ctx, rawMsg, lastErr)
	require.NoError(t, err)

	assert.True(t, gotMsg.IsKafka())
	gotGroup, gerr := gotMsg.KafkaGroup()
	require.NoError(t, gerr)
	assert.Equal(t, "unit-group", gotGroup)
	assert.Equal(t, topic, gotMsg.Queue)
	assert.Equal(t, []byte("m1"), gotMsg.Data)
	assert.Equal(t, lastErr, gotErr)

	var id uint64
	var handled, compensated bool
	require.NoError(t, db.Table("failed_listeners").
		Where("topic = ?", topic).
		Order("id DESC").Limit(1).
		Select("id", "handled", "compensated").
		Row().Scan(&id, &handled, &compensated))
	assert.True(t, handled)
	assert.True(t, compensated)

	recs, _, err := failedstore.ListFailures(ctx, db, "listeners", 0, 500)
	require.NoError(t, err)
	for _, r := range recs {
		assert.NotEqual(t, id, r.ID, "已补偿留痕不应出现在未处理列表中")
	}
}

func TestOnDeadLetterBusinessDeadLetterFailureFallsBack(t *testing.T) {
	const topic = "unit.dl-biz-fail"
	cases := []struct {
		name string
		dl   func(ctx context.Context, msg mq.Message, lastErr error) error
	}{
		{
			name: "返回错误",
			dl: func(ctx context.Context, msg mq.Message, lastErr error) error {
				return errors.New("biz dead letter failed")
			},
		},
		{
			name: "panic",
			dl: func(ctx context.Context, msg mq.Message, lastErr error) error {
				panic("biz dead letter panic")
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := failedListenersDB(t, topic)
			captureSlog(t)

			h := &consumerHandler{
				entry: registry.Consumer{
					Topic:   topic,
					Handler: &fakeDeadLetter{onDeadLetter: tc.dl},
				},
			}

			ctx := context.Background()
			var err error
			assert.NotPanics(t, func() {
				err = h.OnDeadLetter(ctx, mq.NewRedisMessage(topic, []byte("m1")), errors.New("boom"))
			})
			require.NoError(t, err)

			var handled bool
			require.NoError(t, db.Table("failed_listeners").
				Where("topic = ?", topic).
				Order("id DESC").Limit(1).
				Select("handled").
				Row().Scan(&handled))
			assert.False(t, handled, "业务死信失败后应回落平台落库（保持未处理）")
		})
	}
}

func TestOnDeadLetterTraceSaveFailureStillSettled(t *testing.T) {
	const topic = "unit.dl-trace-fail"
	buf := captureSlog(t)
	injectPlatformDB(t, func() (*gorm.DB, error) {
		return nil, errors.New("db down")
	})

	h := &consumerHandler{
		entry: registry.Consumer{
			Topic: topic,
			Handler: &fakeDeadLetter{
				onDeadLetter: func(ctx context.Context, msg mq.Message, lastErr error) error {
					return nil
				},
			},
		},
	}

	err := h.OnDeadLetter(context.Background(), mq.NewRedisMessage(topic, []byte("m1")), errors.New("boom"))
	assert.NoError(t, err)
	assert.Contains(t, buf.String(), "queuer consumer compensated trace save failed")
}

func TestBridgeHandleRecoversPanicAsFailure(t *testing.T) {
	const topic = "unit.panic-topic"
	cases := []struct {
		name  string
		entry registry.Consumer
	}{
		{
			name: "Handle 形态",
			entry: registry.Consumer{
				Topic: topic,
				Handle: func(ctx context.Context, topic string, payload []byte) error {
					panic("unit: consumer panic")
				},
			},
		},
		{
			name: "Handler 形态",
			entry: registry.Consumer{
				Topic: topic,
				Handler: &fakeDeadLetter{
					handle: func(ctx context.Context, msg mq.Message) error {
						panic("unit: consumer panic")
					},
				},
			},
		},
	}

	ctx := context.Background()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			buf := captureSlog(t)
			h := &consumerHandler{entry: tc.entry}

			var err error
			require.NotPanics(t, func() {
				err = h.Handle(ctx, mq.NewRedisMessage(topic, []byte("m")))
			}, "panic 不得穿透桥接层")
			require.Error(t, err)
			assert.Contains(t, err.Error(), "unit: consumer panic")
			assert.Contains(t, err.Error(), topic)
			assert.Contains(t, buf.String(), "queuer consume handler panic")
		})
	}
}

func TestBridgeOnDeadLetterRecordsEngine(t *testing.T) {
	const topic = "unit.dl-engine"
	db := failedListenersDB(t, topic)
	captureSlog(t)

	ctx := context.Background()
	h := &consumerHandler{engine: "unit-engine", entry: registry.Consumer{Topic: topic}}
	err := h.OnDeadLetter(ctx, mq.NewRedisMessage(topic, []byte("m1")), errors.New("boom"))
	require.NoError(t, err)

	recs, _, err := failedstore.ListFailures(ctx, db, "listeners", 0, 500)
	require.NoError(t, err)

	var matched *failedstore.FailureRecord
	for i := range recs {
		if recs[i].Topic == topic {
			matched = &recs[i]
			break
		}
	}
	require.NotNil(t, matched, "落库后的失败记录应出现在未处理列表中")
	assert.Equal(t, "unit-engine", matched.Engine, "失败记录应带来源引擎")
}

// TestOnDeadLetterAppliesSingleCallTimeout 业务死信调用与单次失败落库均须带
// 单次写超时（即使外层消息上下文已取消也不继承取消，但具备自身截止时间）。
func TestOnDeadLetterAppliesSingleCallTimeout(t *testing.T) {
	const topic = "unit.dl-timeout"
	db := failedListenersDB(t, topic)
	captureSlog(t)

	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	// 业务死信分支：回调拿到的 ctx 未被外层取消且带有截止时间
	var dlHasDeadline bool
	var dlCtxErr error
	hBiz := &consumerHandler{
		engine: "unit-engine",
		entry: registry.Consumer{
			Topic: topic,
			Handler: &fakeDeadLetter{
				onDeadLetter: func(ctx context.Context, msg mq.Message, lastErr error) error {
					_, dlHasDeadline = ctx.Deadline()
					dlCtxErr = ctx.Err()
					return nil
				},
			},
		},
	}
	require.NoError(t, hBiz.OnDeadLetter(canceled, mq.NewRedisMessage(topic, []byte("m1")), errors.New("boom")))
	assert.NoError(t, dlCtxErr, "业务死信上下文不应继承外层取消")
	assert.True(t, dlHasDeadline, "业务死信调用应带单次超时截止时间")

	// 平台落库分支：经 gorm 回调观察单次写入的上下文是否带截止时间
	var saveHasDeadline bool
	var saveCtxErr error
	const cbName = "test:check_settle_deadline"
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register(cbName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Context != nil {
			_, saveHasDeadline = tx.Statement.Context.Deadline()
			saveCtxErr = tx.Statement.Context.Err()
		}
	}))
	t.Cleanup(func() { _ = db.Callback().Create().Remove(cbName) })

	hSave := &consumerHandler{engine: "unit-engine", entry: registry.Consumer{Topic: topic}}
	require.NoError(t, hSave.OnDeadLetter(canceled, mq.NewRedisMessage(topic, []byte("m2")), errors.New("boom")))
	assert.NoError(t, saveCtxErr, "单次落库上下文不应继承外层取消")
	assert.True(t, saveHasDeadline, "单次落库应带单次超时截止时间")
}
