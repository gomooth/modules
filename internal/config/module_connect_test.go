package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestModuleDBConnect 模块数据库连接名（[modules.<name>].db_connect）：模块段
// 存在且键已配置返回配置值；段存在未配置、模块不存在都回落平台默认连接
// platform（含 Modules 为零值 nil map 的零配置形态）。
func TestModuleDBConnect(t *testing.T) {
	cfg := &ProjectConfig{Modules: map[string]ModuleConfig{
		"orders": {DBConnect: "orders"},
		"plain":  {}, // 段存在但键未配置
	}}

	assert.Equal(t, "orders", cfg.ModuleDBConnect("orders"), "已配置应返回配置值")
	assert.Equal(t, "platform", cfg.ModuleDBConnect("plain"), "段存在未配置应回落 platform")
	assert.Equal(t, "platform", (&ProjectConfig{}).ModuleDBConnect("ghost"), "模块不存在（含零配置）应回落 platform")
}

// TestModuleRedisConnect 模块 Redis 连接名（[modules.<name>].redis_connect）：
// 回落语义同 ModuleDBConnect，缺省连接名 default。
func TestModuleRedisConnect(t *testing.T) {
	cfg := &ProjectConfig{Modules: map[string]ModuleConfig{
		"orders": {RedisConnect: "orders"},
		"plain":  {}, // 段存在但键未配置
	}}

	assert.Equal(t, "orders", cfg.ModuleRedisConnect("orders"), "已配置应返回配置值")
	assert.Equal(t, "default", cfg.ModuleRedisConnect("plain"), "段存在未配置应回落 default")
	assert.Equal(t, "default", (&ProjectConfig{}).ModuleRedisConnect("ghost"), "模块不存在（含零配置）应回落 default")
}
