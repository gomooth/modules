package queuer

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gomooth/framework/retry"
	"github.com/gomooth/mq"
	mqredis "github.com/gomooth/mq-redis"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"server-api/internal/mqhelper"
	"server-api/internal/registry"
	"server-api/internal/store/failedstore"
)

const poisonTopic = "unit.poison-topic"

type poisonHarness struct {
	mr         *miniredis.Miniredis
	client     *goredis.Client
	poisonRuns atomic.Int32
	okRuns     atomic.Int32
}

// newPoisonHarness 启动一套基于 miniredis 的真实 mq-redis 消费运行器；
// 调用方须在调用前完成日志捕获与平台库注入缝的替换。
func newPoisonHarness(t *testing.T) *poisonHarness {
	t.Helper()

	const engine = "test-redis-poison"
	h := &poisonHarness{
		mr: miniredis.RunT(t),
	}

	t.Cleanup(func() { mqhelper.UnregisterEngineForTest(engine) })
	useEngine(t, engine)

	mqhelper.RegisterEngine(engine, func() (mq.IConsumeServer, error) {
		return mqredis.NewConsumer(
			mqredis.WithAddr(h.mr.Addr()),
			mqredis.WithFailedHandler(failedHandler),
			mqredis.WithMaxRetry(2),
			mqredis.WithBackoff(&retry.FixedDelay{Wait: 10 * time.Millisecond}),
			mqredis.WithEmptyQueueSleep(20*time.Millisecond),
		), nil
	})

	registry.RegisterConsumer(registry.Consumer{
		Engine: engine,
		Topic:  poisonTopic,
		Handle: func(ctx context.Context, topic string, payload []byte) error {
			if string(payload) == "poison" {
				h.poisonRuns.Add(1)
				panic("unit: poison message")
			}
			h.okRuns.Add(1)
			return nil
		},
	})

	h.client = goredis.NewClient(&goredis.Options{Addr: h.mr.Addr()})
	t.Cleanup(func() { _ = h.client.Close() })

	ctx := context.Background()
	svr := New(ctx)
	require.NoError(t, svr.Start(ctx))
	// 后注册先执行（LIFO）：确保消费运行器在 miniredis 关闭之前完成停机。
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = svr.Shutdown(shutdownCtx)
	})

	return h
}

func poisonSaved(db *gorm.DB) bool {
	recs, _, err := failedstore.ListFailures(context.Background(), db, "listeners", 0, 500)
	if err != nil {
		return false
	}
	for _, r := range recs {
		if r.Topic == poisonTopic && r.Msg == "poison" {
			return true
		}
	}
	return false
}

func TestRedisEnginePoisonMessageSettled(t *testing.T) {
	captureSlog(t)
	db := failedListenersDB(t, poisonTopic)
	h := newPoisonHarness(t)

	ctx := context.Background()
	queueKey := "queue:" + poisonTopic
	backupKey := queueKey + "_backup"
	// mq-redis 消费端从列表左端出队，RPush 保证先取 poison、后取 ok。
	require.NoError(t, h.client.RPush(ctx, queueKey, "poison").Err())
	require.NoError(t, h.client.RPush(ctx, queueKey, "ok").Err())

	require.Eventually(t, func() bool { return poisonSaved(db) },
		10*time.Second, 20*time.Millisecond, "毒消息应在重试耗尽后落 failed_listeners")
	assert.Equal(t, int32(3), h.poisonRuns.Load(), "首次执行 + 2 次重试")
	require.Eventually(t, func() bool { return h.okRuns.Load() == 1 },
		5*time.Second, 20*time.Millisecond, "毒消息安置后队列应继续消费")
	require.Eventually(t, func() bool {
		n, err := h.client.LLen(ctx, backupKey).Result()
		return err == nil && n == 0
	}, 5*time.Second, 20*time.Millisecond, "已安置的消息应从备份队列移除")
}

func TestRedisEngineSettleFailureRetriesInPlace(t *testing.T) {
	captureSlog(t)
	db := failedListenersDB(t, poisonTopic)
	shortenSettleBackoff(t)

	var dbDown atomic.Bool
	dbDown.Store(true)
	var saveCalls atomic.Int32
	injectPlatformDB(t, func() (*gorm.DB, error) {
		if dbDown.Load() {
			saveCalls.Add(1)
			return nil, errors.New("unit: db unavailable")
		}
		return db, nil
	})

	h := newPoisonHarness(t)

	ctx := context.Background()
	queueKey := "queue:" + poisonTopic
	backupKey := queueKey + "_backup"
	// RPush 使 ok 排在 poison 之后，验证落库重试期间后续消息真实等待。
	require.NoError(t, h.client.RPush(ctx, queueKey, "poison").Err())
	require.NoError(t, h.client.RPush(ctx, queueKey, "ok").Err())

	require.Eventually(t, func() bool { return saveCalls.Load() >= 3 },
		10*time.Second, 20*time.Millisecond, "落库失败应就地退避重试")
	assert.Equal(t, int32(3), h.poisonRuns.Load(), "安置重试期间处理器不得重复执行")
	assert.Equal(t, int32(0), h.okRuns.Load(), "落库重试期间队列后面的消息应等待")

	backupLen, err := h.client.LLen(ctx, backupKey).Result()
	require.NoError(t, err)
	assert.Equal(t, int64(1), backupLen, "未安置的消息不得从备份队列移除")
	assert.False(t, poisonSaved(db), "落库失败期间不应产生失败记录")

	dbDown.Store(false)
	require.Eventually(t, func() bool { return poisonSaved(db) },
		15*time.Second, 20*time.Millisecond, "失败表恢复后应自动安置")
	require.Eventually(t, func() bool { return h.okRuns.Load() == 1 },
		5*time.Second, 20*time.Millisecond, "安置完成后队列继续消费")
	require.Eventually(t, func() bool {
		n, err := h.client.LLen(ctx, backupKey).Result()
		return err == nil && n == 0
	}, 5*time.Second, 20*time.Millisecond, "已安置的消息应从备份队列移除")
	assert.Equal(t, int32(3), h.poisonRuns.Load(), "全程处理器只执行首轮的 3 次")
}
