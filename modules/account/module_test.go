// 纯单测范本：零 setup、不读配置、不碰 storage（三档测试约定，与 mooth
// 新模块产物 module_test.go 同形态——模板自带模块对齐产物形态）。
package account_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/registry"
	"server-api/modules"
	"server-api/modules/account"
)

// TestModuleRegisteredViaManifest 验证清单装配链路：RegisterAll 幂等、
// Facade 单例就位。
func TestModuleRegisteredViaManifest(t *testing.T) {
	// RegisterAll 装配的模块可能登记 registry 注入位（如市场模块的角色段），
	// 注册态不清理会泄漏到同包下一轮迭代的「默认态」断言——注册即挂清理。
	t.Cleanup(registry.ResetForTest)

	modules.RegisterAll()
	modules.RegisterAll() // 幂等：重复登记不 panic

	assert.NotNil(t, account.Facade)
}

// TestOpenapiFaceMiddlewareRegistered 装配清单注册验证：RegisterAll 后
// openapi 端口面级件工厂在册（幂等键接线；注册态清理防泄漏）。
func TestOpenapiFaceMiddlewareRegistered(t *testing.T) {
	t.Cleanup(registry.ResetForTest)

	modules.RegisterAll()

	factories := registry.PortMiddlewares(registry.PortOpenAPI)
	require.NotEmpty(t, factories, "openapi 端口面级件工厂应在册（account 幂等件注册）")
}
