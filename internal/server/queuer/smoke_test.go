package queuer

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/mqhelper"
)

// TestRedisPusherExample redis 生产者冒烟（miniredis 真链路——默认形态唯一
// 引擎；本测试必须在 queuer 包跑，engines.go 的 init 在此二进制链接，
// 生产注册表可达；mqhelper 包链接不到该注册）。
// 经 EngineProducer 走注册表而非 GetProducer 单例：Shutdown 用例的 cleanup
// 会 UnregisterProducerForTest 复位单例闩锁（复跑防线），但 EngineProducer
// 每测新构造、与单例生命周期互不复用（形态同 commands_test.go 的 replay
// 全链路先例：Start 后 Produce）——不依赖任何用例的注册/闩锁时序。
func TestRedisPusherExample(t *testing.T) {
	mr := miniredis.RunT(t)

	savedEngine := config.Current().Producer.Engine
	savedAddr := config.Current().Producer.Redis.Addr
	config.Current().Producer.Engine = "redis"
	config.Current().Producer.Redis.Addr = mr.Addr()
	t.Cleanup(func() {
		config.Current().Producer.Engine = savedEngine
		config.Current().Producer.Redis.Addr = savedAddr
	})

	p, err := mqhelper.EngineProducer("redis")
	require.NoError(t, err, "engines.go init 登记的 redis 生产工厂应可达")
	require.NoError(t, p.Start(context.Background()))
	t.Cleanup(func() { _ = p.Shutdown(context.Background()) })

	require.NoError(t, p.Produce(context.Background(), "smoke-redis-topic", []byte("smoke")))

	// 校验客户端读配置库号：工厂遵守 [producer.redis].db（库号/密码遵守的专项
	// 断言见 engines_test.go）
	client := goredis.NewClient(&goredis.Options{
		Addr: mr.Addr(),
		DB:   config.Current().Producer.Redis.DB,
	})
	defer func() { _ = client.Close() }()
	n, err := client.LLen(context.Background(), "queue:smoke-redis-topic").Result()
	require.NoError(t, err)
	require.Equal(t, int64(1), n, "produce 应落 redis 队列（queue: 前缀，成环 produce 半边）")
}
