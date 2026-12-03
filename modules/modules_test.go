package modules

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/internal/registry"
)

// TestRegisterAllWiresRegistry 装配清单登记态完整性（市场仓形态：模板
// 出厂模块 + rbac 成品模块——清单内每个模块的面/任务/命令/消费者经
// RegisterAll 落进 registry；探针组与平台命令在 cmd/server/main.go
// 装配层另行登记，由子进程端到端实证）。
// 断言取精确值：新增/删除模块导致登记面数变化时，本守护红——清单变化
// 须过目（mooth 重生成清单后同步更新此断言即维护动作）。
func TestRegisterAllWiresRegistry(t *testing.T) {
	t.Cleanup(func() {
		registry.ResetForTest()
		global.ResetForTest()
	})

	RegisterAll()

	assert.Len(t, registry.Routes(registry.PortUser), 1, "用户端端口模块面登记数（account userapi）")
	assert.Len(t, registry.Routes(registry.PortAdmin), 4, "管理端端口模块面登记数（account adminapi + audit 门控 + system adminapi + rbac adminapi）")
	assert.Len(t, registry.Routes(registry.PortOpenAPI), 2, "开放面端口模块面登记数（account openapi + system openapi）")

	// 任务/命令/消费者（example 模块全形态登记 + shared 平台命令 + rbac 自举命令）
	assert.NotEmpty(t, registry.Jobs(), "任务登记应为非空（example.simple）")
	if _, ok := registry.CommandByName("example-simple"); !ok {
		t.Error("模块命令 example-simple 应已登记")
	}
	if _, ok := registry.CommandByName("rbac:sync-permissions"); !ok {
		t.Error("模块命令 rbac:sync-permissions 应已登记（rbac 路由权限点同步）")
	}
	if _, ok := registry.CommandByName("lang:reload"); !ok {
		t.Error("平台命令 lang:reload 应已登记（sharedlang.RegisterCommands）")
	}
	assert.NotEmpty(t, registry.Consumers(), "消费者登记应为非空（example redis）")

	// 启动钩子（account 管理员种子）
	require.NotEmpty(t, registry.BootHooks(), "启动钩子应为非空（account 管理员种子）")
}
