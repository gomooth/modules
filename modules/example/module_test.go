// 纯单测范本：零 setup、不读配置、不碰 storage（——
// registry 断言零依赖；example-simple 执行链容错（facade 调用与 PublishTest
// 失败均仅告警），无 producer/DB 配置不致失败。克隆者照抄本形态。
package example_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/registry"
	"server-api/modules"
	"server-api/modules/example"
)

// TestCommandsRegisteredViaManifest 验证清单装配的命令链路（终审 Important #2：
// 计划 Task 15 Step 3 的测试）。example-simple 经 registry 执行、
// lang:reload 在 shared 注册；重复 RegisterAll 幂等（重名 warn 跳过）。
func TestCommandsRegisteredViaManifest(t *testing.T) {
	modules.RegisterAll()
	// 幂等：重复登记不 panic（Command 重名 warn 跳过）
	modules.RegisterAll()

	cmd, ok := registry.CommandByName("example-simple")
	require.True(t, ok, "example-simple 应经清单注册")
	assert.NoError(t, cmd.Run(context.Background(), map[string]string{"k1": "v1"}))

	_, ok = registry.CommandByName("lang:reload")
	assert.True(t, ok, "lang:reload 应在 shared 注册")
}

// TestRedisConsumerOnly example 模块收敛 redis 单引擎消费者演示（V2：四引擎
// 演示收敛为 redis 单演示；自调 Register 幂等，不依赖同包其他测试的注册顺序——
// 本测试二进制内只有 example 登记消费者，可全量断言无非 redis 登记项）。
func TestRedisConsumerOnly(t *testing.T) {
	example.Module.Register()

	redisTest := false
	var nonRedis []registry.Consumer
	for _, c := range registry.Consumers() {
		if c.Engine == "redis" && c.Topic == "test" {
			redisTest = true
		}
		if c.Engine != "redis" {
			nonRedis = append(nonRedis, c)
		}
	}
	assert.True(t, redisTest, "example 应登记 redis 引擎消费者（topic=test）")
	assert.Empty(t, nonRedis, "example 不应登记非 redis 引擎消费者: %+v", nonRedis)
}
