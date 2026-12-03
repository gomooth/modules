package account

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/helper"
	"server-api/modules/account/internal/model"
)

// TestAdminGuardInjectedSection 管理端守卫角色段反转（注入位契约）：
// 默认链长度与形态不变（出厂等价）；注入后角色段被替换为注入件
// （段位置恒为链中第 4 件：RESTFul、JWT、面绑定 faceGuard 之后）；
// 复位后回出厂形态。
func TestAdminGuardInjectedSection(t *testing.T) {
	// 注册即挂清理：消除复跑迭代间的跑序耦合（测试专用复位；生产禁用）
	t.Cleanup(registry.ResetForTest)

	base := helper.AdminGuard()
	baseLen := len(base)
	require.GreaterOrEqual(t, baseLen, 4, "守卫链应至少含 RESTFul/JWT/面绑定/角色段四件")

	// 未注入时角色段为出厂 WithRole 件（行为基线由 guard_flow 既有用例守护）
	_, injected := registry.AdminRoleCheck()
	assert.False(t, injected, "默认态不应注入")

	var hit bool
	registry.RegisterAdminRoleCheck(func() gin.HandlerFunc {
		return func(c *gin.Context) { hit = true; c.AbortWithStatus(200) }
	})

	chain := helper.AdminGuard()
	assert.Len(t, chain, baseLen, "注入替换段，链长度应不变")

	// 段位置契约：角色段恒在链中第 4 位（index 3）——注入件经行为可观测
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/admin/account/users", nil)
	chain[3](c)
	assert.True(t, hit, "注入件应位于角色段位（链中第 4 件）且可执行")
	assert.True(t, c.IsAborted(), "注入件 abort 生效")

	// 复位后回出厂形态：链长度恢复且第 4 位不再是注入件（hit 不再触发）
	registry.ResetForTest()
	restored := helper.AdminGuard()
	assert.Len(t, restored, baseLen, "复位后链长度恢复出厂")

	hit = false
	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	c2.Request = httptest.NewRequest("GET", "/admin/account/users", nil)
	restored[3](c2)
	assert.False(t, hit, "复位后角色段回出厂 WithRole（非注入件）")
}

// TestFacadeGuardFactories facade 鉴权组合件工厂出口：
// 四个出口经 facade 转发模块内组合单点，返回非空中间件链。
func TestFacadeGuardFactories(t *testing.T) {
	assert.NotEmpty(t, Facade.UserGuard())
	assert.NotEmpty(t, Facade.AdminGuard())
	assert.NotEmpty(t, Facade.OpenapiAuth())
	assert.NotEmpty(t, Facade.OpenapiAuthWithoutSign())
}

// TestFacadeParseOpenAPP 三方应用上下文解析剥密钥（AppSecret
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
	// uint8 会把负半域回绕 254/255）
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

// TestHasAnyRoleUnknownRoleFailSecure 未知角色名的安全侧语义：返回
// false + Warn（曾折叠为 RoleUser——调用方问「有无 editor 角色」实答
// 「有无 user 角色」，fail-open 陷阱；跨模块消费方传自定义角色名时语义
// 反转，行为变更记 CHANGELOG）。已知角色名行为不变。
func TestHasAnyRoleUnknownRoleFailSecure(t *testing.T) {
	flushLoginRateLimitKeys(t)
	ctx := context.Background()
	account := "hasanyrole-unknown-t@t.com"
	createGuardFlowUser(t, account, "role-pass-123", "角色判定测试", int8(RoleUser))

	var userID int64
	db, _ := global.Database().Get("platform")
	require.NoError(t, db.Raw("SELECT id FROM users WHERE account = ?", account).Scan(&userID).Error)
	require.NotZero(t, userID)

	// 已知角色：行为不变
	ok, err := Facade.HasAnyRole(ctx, userID, "user")
	require.NoError(t, err)
	assert.True(t, ok, "已知角色 user 判定不变")

	ok, err = Facade.HasAnyRole(ctx, userID, "super")
	require.NoError(t, err)
	assert.False(t, ok, "无 super 角色应 false")

	// 未知角色：fail-secure（曾折叠 RoleUser 即 true）
	ok, err = Facade.HasAnyRole(ctx, userID, "editor")
	require.NoError(t, err)
	assert.False(t, ok, "未知角色名应按无匹配处理（fail-secure），不得折叠为 user")

	// 混合已知未知：已知仍生效
	ok, err = Facade.HasAnyRole(ctx, userID, "editor", "user")
	require.NoError(t, err)
	assert.True(t, ok, "混合列表里已知角色仍生效")
}
