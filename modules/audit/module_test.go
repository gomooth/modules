// 纯单测范本：零 setup、不读配置、不碰 storage（三档测试约定，范本见模板仓
// modules/example）。write-once 语义：add-face/add-consumer 不回写本文件，
// 克隆者在此文件上手写扩展。
package audit_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"server-api/modules"
	"server-api/modules/audit"
)

// TestModuleRegisteredViaManifest 验证清单装配链路：RegisterAll 重复调用
// 不 panic（注意：会向全局 registry 追加重复登记——真实进程仅调用一次，
// 此处仅验证装配不炸）、Facade 单例就位。
func TestModuleRegisteredViaManifest(t *testing.T) {
	modules.RegisterAll()
	modules.RegisterAll() // 重复登记不 panic（幂等性不成立，语义见上注）

	assert.NotNil(t, audit.Facade)
}
