package account

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/registry"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/helper"
	"server-api/modules/account/internal/model"
)

// TestAdminGuardInjectedSection 管理端守卫角色段反转（注入位契约）：
// 默认链长度与形态不变（出厂等价）；注入后角色段被替换为注入件
// （段位置恒为链中第 3 件：RESTFul、JWT 之后）；复位后回出厂形态。
func TestAdminGuardInjectedSection(t *testing.T) {
	// 注册即挂清理：消除复跑迭代间的跑序耦合（测试专用复位；生产禁用）
	t.Cleanup(registry.ResetForTest)

	base := helper.AdminGuard()
	baseLen := len(base)
	require.GreaterOrEqual(t, baseLen, 3, "守卫链应至少含 RESTFul/JWT/角色段三件")

	// 未注入时角色段为出厂 WithRole 件（行为基线由 guard_flow 既有用例守护）
	_, injected := registry.AdminRoleCheck()
	assert.False(t, injected, "默认态不应注入")

	var hit bool
	registry.RegisterAdminRoleCheck(func() gin.HandlerFunc {
		return func(c *gin.Context) { hit = true; c.AbortWithStatus(200) }
	})

	chain := helper.AdminGuard()
	assert.Len(t, chain, baseLen, "注入替换段，链长度应不变")

	// 段位置契约：角色段恒在链中第 3 位（index 2）——注入件经行为可观测
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/admin/account/users", nil)
	chain[2](c)
	assert.True(t, hit, "注入件应位于角色段位（链中第 3 件）且可执行")
	assert.True(t, c.IsAborted(), "注入件 abort 生效")

	// 复位后回出厂形态：链长度恢复且第 3 位不再是注入件（hit 不再触发）
	registry.ResetForTest()
	restored := helper.AdminGuard()
	assert.Len(t, restored, baseLen, "复位后链长度恢复出厂")

	hit = false
	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	c2.Request = httptest.NewRequest("GET", "/admin/account/users", nil)
	restored[2](c2)
	assert.False(t, hit, "复位后角色段回出厂 WithRole（非注入件）")
}

// TestFacadeGuardFactories facade 鉴权组合件工厂出口（spec D1）：
// 四个出口经 facade 转发模块内组合单点，返回非空中间件链。
func TestFacadeGuardFactories(t *testing.T) {
	assert.NotEmpty(t, Facade.UserGuard())
	assert.NotEmpty(t, Facade.AdminGuard())
	assert.NotEmpty(t, Facade.OpenapiAuth())
	assert.NotEmpty(t, Facade.OpenapiAuthWithoutSign())
}

// TestFacadeParseOpenAPP 三方应用上下文解析剥密钥（spec D1：AppSecret
// 永不出模块——OpenAPPBrief 无 Secret 字段即编译期保证）。
func TestFacadeParseOpenAPP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set(helper.OpenAPPIDKey, &model.OpenAPP{
		AppID:     "app-1",
		AppSecret: "s3cret",
		State:     attr.OpenAPPStateNormal,
	})

	brief, err := Facade.ParseOpenAPP(c)
	assert.NoError(t, err)
	assert.Equal(t, "app-1", brief.AppID)
	// int8 值域（attr.OpenAPPState 含负值态 Forbidden=-2/Stopped=-1——
	// 终审 Minor #1：uint8 会把负半域回绕 254/255）
	assert.Equal(t, int8(attr.OpenAPPStateNormal), brief.State)
}

// TestFacadeParseOpenAPPMissing 未经鉴权链的上下文：返回零值不报错
// （对齐既有 helper.ParseOpenAPP 语义——无键=(nil, nil)）。
func TestFacadeParseOpenAPPMissing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	brief, err := Facade.ParseOpenAPP(c)
	assert.NoError(t, err)
	assert.Empty(t, brief.AppID)
}
