package queuer

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/mqhelper"
)

// pointProducerRedisAt 把 [producer.redis] 指向 mr 并给定库号/密码，用例结束还原
// （engines.go 的生产工厂在构造时读取该配置段）。
func pointProducerRedisAt(t *testing.T, mr *miniredis.Miniredis, db int, password string) {
	t.Helper()
	rc := &config.Current().Producer.Redis
	saved := *rc
	rc.Addr, rc.DB, rc.Password = mr.Addr(), db, password
	t.Cleanup(func() { *rc = saved })
}

// queueLen 按给定连接选项读队列长度（独立校验客户端，不经被测工厂）。
func queueLen(t *testing.T, opts *goredis.Options, key string) int64 {
	t.Helper()
	client := goredis.NewClient(opts)
	defer func() { _ = client.Close() }()
	n, err := client.LLen(context.Background(), key).Result()
	require.NoError(t, err)
	return n
}

// TestRedisProducerFactoryUsesConfiguredDB redis 生产者工厂遵守 [producer.redis].db：
// 生产落配置库号（DB 3），DB 0 不得出现。历史缺陷：mq-redis 的 NewProducer 不读
// ProducerConfig.DB，工厂未透传连接选项即恒写 DB 0，而消费引擎按配置取库——
// 生产者与消费者不同库，事件静默丢失且无任何报错。
func TestRedisProducerFactoryUsesConfiguredDB(t *testing.T) {
	mr := miniredis.RunT(t)
	pointProducerRedisAt(t, mr, 3, "")

	p, err := mqhelper.EngineProducer("redis")
	require.NoError(t, err, "engines.go init 登记的 redis 生产工厂应可达")
	require.NoError(t, p.Start(context.Background()))
	t.Cleanup(func() { _ = p.Shutdown(context.Background()) })
	require.NoError(t, p.Produce(context.Background(), "factory-db-topic", []byte("payload")))

	const key = "queue:factory-db-topic"
	assert.Equal(t, int64(1),
		queueLen(t, &goredis.Options{Addr: mr.Addr(), DB: 3}, key),
		"消息应落在配置的库号（[producer.redis].db = 3）")
	assert.Zero(t,
		queueLen(t, &goredis.Options{Addr: mr.Addr(), DB: 0}, key),
		"DB 0 不得出现消息（历史缺陷：恒写 DB 0）")
}

// TestRedisProducerFactoryUsesConfiguredPassword redis 生产者工厂遵守
// [producer.redis].auth：带密码的 Redis 上可建连并生产。历史缺陷：Password 未
// 透传，连接不带认证——requirepass 部署下生产者启动即 NOAUTH 失败。
func TestRedisProducerFactoryUsesConfiguredPassword(t *testing.T) {
	const password = "factory-auth-pass"
	mr := miniredis.RunT(t)
	mr.RequireAuth(password)
	pointProducerRedisAt(t, mr, 3, password)

	// 夹具自证：无密码连接确实被拒（防止认证要求失效时用例空转）
	noauth := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	defer func() { _ = noauth.Close() }()
	assert.Error(t, noauth.Ping(context.Background()).Err(), "夹具自证：无密码连接应被拒")

	p, err := mqhelper.EngineProducer("redis")
	require.NoError(t, err, "engines.go init 登记的 redis 生产工厂应可达")
	require.NoError(t, p.Start(context.Background()), "配置密码应透传：带密码的 Redis 上应能建连")
	t.Cleanup(func() { _ = p.Shutdown(context.Background()) })
	require.NoError(t, p.Produce(context.Background(), "factory-auth-topic", []byte("payload")))

	assert.Equal(t, int64(1),
		queueLen(t, &goredis.Options{Addr: mr.Addr(), Password: password, DB: 3}, "queue:factory-auth-topic"),
		"消息应经认证连接落到配置库号")
}
