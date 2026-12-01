// 纯单测范本：零 setup、不读配置、不碰 storage（三档测试约定，与 mooth
// 新模块产物 module_test.go 同形态——模板自带模块对齐产物形态）。
package account_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"server-api/modules"
	"server-api/modules/account"
)

// TestModuleRegisteredViaManifest 验证清单装配链路：RegisterAll 幂等、
// Facade 单例就位。
func TestModuleRegisteredViaManifest(t *testing.T) {
	modules.RegisterAll()
	modules.RegisterAll() // 幂等：重复登记不 panic

	assert.NotNil(t, account.Facade)
}
