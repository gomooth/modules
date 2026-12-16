package rbac

import (
	"context"
	"testing"

	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
)

// setDefaultRoleConfig 注入 [modules.rbac].default_role（nil=删除键即未配置；
// 非 string 值用于类型异常分支）。
func setDefaultRoleConfig(t *testing.T, value interface{}) {
	t.Helper()
	if config.Current().Modules == nil {
		config.Current().Modules = map[string]config.ModuleConfig{}
	}
	modules := config.Current().Modules
	old, had := modules["rbac"]
	mc := old
	if mc.Extras == nil {
		mc.Extras = map[string]interface{}{}
	}
	if value == nil {
		delete(mc.Extras, "default_role")
	} else {
		mc.Extras["default_role"] = value
	}
	modules["rbac"] = mc
	t.Cleanup(func() {
		delete(mc.Extras, "default_role")
		if had {
			modules["rbac"] = old
		} else {
			delete(modules, "rbac")
		}
	})
}

// TestModuleRegistersAdminRoleHook 模块 Register 相位登记管理端默认角色钩子
// （四函数齐备），各函数语义：
//   - IsSuper 直查库判定 super 持有人（缓存快照不得放大为超管判定）；
//   - CheckDefaultRole 仅启用的普通角色可作默认角色（super/停用/不存在皆 false）；
//   - BindRole 仅可作默认角色的角色可绑（super 永不经此发放），拒绝错误携带
//     原因文案（不存在/停用/super 保留角色）、同一 Forbidden 码，重复绑定幂等；
//   - FallbackDefaultRoleID 取 [modules.rbac] default_role：未配置/不存在/停用/
//     super 保留角色/类型异常皆 0，启用普通角色返回其 id。
//
// 兜底配置为 super 保留角色与配置类型异常两条路径会打 WARN：日志捕获到缓冲
// （用例输出保持干净），并据缓冲断言告警确实留痕。
func TestModuleRegistersAdminRoleHook(t *testing.T) {
	logs := captureLogs(t)
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{}))

	registry.ResetForTest()
	t.Cleanup(registry.ResetForTest)
	Module.Register()

	hook, ok := registry.AdminRoleHookFunc()
	require.True(t, ok, "Module.Register 后管理端默认角色钩子应已登记")
	require.NotNil(t, hook.IsSuper, "IsSuper 必填")
	require.NotNil(t, hook.CheckDefaultRole, "CheckDefaultRole 应齐备")
	require.NotNil(t, hook.BindRole, "BindRole 应齐备")
	require.NotNil(t, hook.FallbackDefaultRoleID, "FallbackDefaultRoleID 应齐备")

	const superUID, normalUID, bindUID = uint(611), uint(612), uint(613)
	cleanup := func() {
		cleanSuperState(t, superUID)
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id IN (?, ?)", normalUID, bindUID)
		db.Exec("DELETE FROM roles WHERE title IN ('hook-normal', 'hook-disabled')")
	}
	cleanup()
	t.Cleanup(cleanup)

	// IsSuper 直查库：先让缓存路径给 superUID 落一份「无角色」快照，绑定后不经
	// 失效即判定——钩子必须读到真实绑定（权威读，不吃缓存快照）
	_, err := core.RolesOfUserCached(ctx, superUID)
	require.NoError(t, err)
	superID := seedLiveSuper(t, superUID)
	normal := &model.Role{Title: "hook-normal", State: 1}
	disabled := &model.Role{Title: "hook-disabled", State: 0}
	require.NoError(t, dao.NewRole().Create(ctx, normal))
	require.NoError(t, dao.NewRole().Create(ctx, disabled))
	_, err = dao.NewRbacUserRole().BindFirstOrCreate(ctx, normalUID, normal.ID)
	require.NoError(t, err)

	is, err := hook.IsSuper(ctx, superUID)
	require.NoError(t, err)
	assert.True(t, is, "super 持有人应为超管（直查库，不吃缓存快照）")
	is, err = hook.IsSuper(ctx, normalUID)
	require.NoError(t, err)
	assert.False(t, is, "普通角色持有人不是超管")
	is, err = hook.IsSuper(ctx, bindUID)
	require.NoError(t, err)
	assert.False(t, is, "无绑定用户不是超管")

	// CheckDefaultRole
	check := func(roleID uint, want bool, msg string) {
		t.Helper()
		got, err := hook.CheckDefaultRole(ctx, roleID)
		require.NoError(t, err)
		assert.Equal(t, want, got, msg)
	}
	check(superID, false, "super 保留角色不可作默认角色")
	check(disabled.ID, false, "停用角色不可作默认角色")
	check(normal.ID, true, "启用普通角色可作默认角色")
	check(1<<30, false, "不存在的角色折叠为 false 而非报错")

	// BindRole：拒绝错误携带原因文案（不存在/停用/super 保留角色），同一
	// Forbidden 码——调用方日志据此可诊断
	for _, tc := range []struct {
		name   string
		roleID uint
		reason string
	}{
		{"super 保留角色", superID, "super reserved role"},
		{"停用角色", disabled.ID, "disabled"},
		{"不存在的角色", 1 << 30, "not found"},
	} {
		err := hook.BindRole(ctx, bindUID, tc.roleID)
		require.Error(t, err, "%s 拒绝绑定", tc.name)
		assert.True(t, xerror.IsXCode(err, xcode.Forbidden), "%s：拒绝错误同一 Forbidden 码，got %v", tc.name, err)
		assert.ErrorContains(t, err, tc.reason, "%s：拒绝原因应在错误文案中", tc.name)
	}
	assert.EqualValues(t, 0, validBindCount(t, bindUID), "拒绝的绑定零写入")
	require.NoError(t, hook.BindRole(ctx, bindUID, normal.ID), "启用的普通角色可绑")
	assert.EqualValues(t, 1, validBindCount(t, bindUID), "绑定生效")
	require.NoError(t, hook.BindRole(ctx, bindUID, normal.ID), "重复绑定幂等不报错")
	assert.EqualValues(t, 1, validBindCount(t, bindUID), "重复绑定不增行")

	// FallbackDefaultRoleID
	fallback := func(want uint, msg string) {
		t.Helper()
		got, err := hook.FallbackDefaultRoleID(ctx)
		require.NoError(t, err)
		assert.Equal(t, want, got, msg)
	}
	setDefaultRoleConfig(t, nil)
	fallback(0, "未配置 → 0")
	setDefaultRoleConfig(t, "hook-missing")
	fallback(0, "配置为不存在的角色 → 0")
	setDefaultRoleConfig(t, "hook-disabled")
	fallback(0, "配置为停用角色 → 0")
	logs.Reset()
	setDefaultRoleConfig(t, core.RoleSuper)
	fallback(0, "配置为 super 保留角色 → 0（绝不把 super 当注册兜底）")
	assert.True(t, logHas(logs, "WARN", "default_role 配置为 super 保留角色"), "兜底配置为 super 须告警留痕")
	logs.Reset()
	setDefaultRoleConfig(t, 42)
	fallback(0, "配置类型异常按未配置 → 0")
	assert.True(t, logHas(logs, "WARN", "default_role 配置类型异常"), "配置类型异常须告警留痕")
	setDefaultRoleConfig(t, "hook-normal")
	fallback(normal.ID, "配置为启用普通角色 → 其 id")
}
