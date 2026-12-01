// 纯单测范本：零 setup、不读配置、不碰 storage（三档测试约定，范本见模板仓
// modules/example）。write-once 语义：add-face/add-consumer 不回写本文件，
// 克隆者在此文件上手写扩展。
package rbac_test

import (
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"

	"server-api/internal/registry"
	"server-api/modules"
	"server-api/modules/rbac"
)

// TestModuleRegisteredViaManifest 验证清单装配链路（真装配断言）：
// RegisterAll 后 rbac 的路由登记、迁移登记、守卫/登录闸注入全部就位——
// 防清单缺失回归。
func TestModuleRegisteredViaManifest(t *testing.T) {
	registry.ResetForTest() // 清同进程先跑用例（migrate_test 直调 Register）的残留挂载
	t.Cleanup(registry.ResetForTest)
	modules.RegisterAll()

	assert.NotNil(t, rbac.Facade)

	// 路由真挂载：admin 端口路由集合含 rbac 前缀
	gin.SetMode(gin.TestMode)
	router := gin.New()
	for _, mount := range registry.Routes(registry.PortAdmin) {
		mount(router)
	}
	hasRbac := false
	for _, r := range router.Routes() {
		if strings.HasPrefix(r.Path, "/admin/rbac/") {
			hasRbac = true
			break
		}
	}
	assert.True(t, hasRbac, "RegisterAll 后应含 /admin/rbac 路由（清单缺失回归）")

	// 守卫/登录闸注入位
	_, roleInjected := registry.AdminRoleCheck()
	assert.True(t, roleInjected, "守卫角色段注入位应就位")
	_, gateInjected := registry.AdminLoginGate()
	assert.True(t, gateInjected, "登录闸注入位应就位")

	// 迁移登记非空
	assert.NotEmpty(t, registry.Migrations(), "迁移登记应就位")
}
