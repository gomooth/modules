package rbac

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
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

// logAttr 缓冲日志中是否存在指定级别且顶层结构化属性含指定键值对的记录
// （JSONHandler 把 slog 属性平铺为顶层键——与 logHas 的 msg 子串断言对仗）。
func logAttr(logs *bytes.Buffer, level, key, value string) bool {
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		if line == "" {
			continue
		}
		var rec map[string]interface{}
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			continue
		}
		if rec["level"] == level && rec[key] == value {
			return true
		}
	}
	return false
}

// TestFallbackDefaultRoleWarnsWhenMissing 配置了但角色不存在：折叠 (0, nil)
// 且告警点名配置键与角色名——兜底失效不再静默。
func TestFallbackDefaultRoleWarnsWhenMissing(t *testing.T) {
	logs := captureLogs(t)
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}))
	db.Exec("DELETE FROM roles WHERE title = ?", "开发")
	t.Cleanup(func() { db.Exec("DELETE FROM roles WHERE title = ?", "开发") })

	setDefaultRoleConfig(t, "开发")
	got, err := fallbackDefaultRoleID(ctx)
	require.NoError(t, err)
	assert.Zero(t, got, "角色不存在折叠为 0")
	assert.True(t, logHas(logs, "WARN", "default_role"), "不存在须告警留痕（点名配置键）")
	assert.True(t, logHas(logs, "WARN", "不存在"), "告警点名不存在态")
	assert.True(t, logAttr(logs, "WARN", "role", "开发"), "告警点名角色名（结构化属性）")
}

// TestFallbackDefaultRoleWarnsWhenDisabled 配置了但角色已停用：折叠 (0, nil)
// 且告警点名配置键、角色名与停用态。
func TestFallbackDefaultRoleWarnsWhenDisabled(t *testing.T) {
	logs := captureLogs(t)
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}))
	db.Exec("DELETE FROM roles WHERE title = ?", "开发")
	t.Cleanup(func() { db.Exec("DELETE FROM roles WHERE title = ?", "开发") })
	disabled := &model.Role{Title: "开发", State: 0}
	require.NoError(t, dao.NewRole().Create(ctx, disabled))

	setDefaultRoleConfig(t, "开发")
	got, err := fallbackDefaultRoleID(ctx)
	require.NoError(t, err)
	assert.Zero(t, got, "停用角色折叠为 0")
	assert.True(t, logHas(logs, "WARN", "default_role"), "停用须告警留痕（点名配置键）")
	assert.True(t, logHas(logs, "WARN", "停用"), "告警点名停用态")
	assert.True(t, logAttr(logs, "WARN", "role", "开发"), "告警点名角色名（结构化属性）")
}

// TestFallbackDefaultRoleUnconfiguredSilent 未配置：静默折叠 (0, nil)——
// 未配置是合理形态，不是故障。
func TestFallbackDefaultRoleUnconfiguredSilent(t *testing.T) {
	logs := captureLogs(t)
	ctx := context.Background()

	setDefaultRoleConfig(t, nil)
	got, err := fallbackDefaultRoleID(ctx)
	require.NoError(t, err)
	assert.Zero(t, got, "未配置折叠为 0")
	assert.False(t, logHas(logs, "WARN", "default_role"), "未配置零告警")
}

// TestFallbackDefaultRoleSuperStillWarns 配置为 super 保留角色：既有告警与
// 折叠行为不变（须存在 super 角色行走保留名分支）。
func TestFallbackDefaultRoleSuperStillWarns(t *testing.T) {
	logs := captureLogs(t)
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}))
	db.Exec("DELETE FROM roles WHERE title = ?", core.RoleSuper)
	t.Cleanup(func() { db.Exec("DELETE FROM roles WHERE title = ?", core.RoleSuper) })
	super := &model.Role{Title: core.RoleSuper, State: 1}
	require.NoError(t, dao.NewRole().Create(ctx, super))

	setDefaultRoleConfig(t, core.RoleSuper)
	got, err := fallbackDefaultRoleID(ctx)
	require.NoError(t, err)
	assert.Zero(t, got, "super 保留角色折叠为 0")
	assert.True(t, logHas(logs, "WARN", "default_role"), "super 保留名告警不变")
	assert.True(t, logHas(logs, "WARN", "super 保留角色"), "钉死保留名分支文案")
}

// stubRoleDAO 覆写 FirstByTitle 的角色 DAO 桩（嵌入真实实现，仅替换被测方法）。
type stubRoleDAO struct {
	dao.IRole
}

func (s *stubRoleDAO) FirstByTitle(context.Context, string) (*model.Role, error) {
	return nil, errors.New("db down")
}

// TestFallbackDefaultRoleQueryErrorPropagates 查询失败（非 NotFound）：返回
// 错误不吞、不告警——告警只属于「解析到了但不可用」，故障原样上抛。
func TestFallbackDefaultRoleQueryErrorPropagates(t *testing.T) {
	logs := captureLogs(t)
	ctx := context.Background()

	old := newRoleDAO
	newRoleDAO = func() dao.IRole { return &stubRoleDAO{dao.NewRole()} }
	t.Cleanup(func() { newRoleDAO = old })

	setDefaultRoleConfig(t, "开发")
	got, err := fallbackDefaultRoleID(ctx)
	require.Error(t, err, "查询失败应返回错误而非吞掉")
	assert.ErrorContains(t, err, "db down")
	assert.Zero(t, got)
	assert.False(t, logHas(logs, "WARN", "default_role"), "故障路径不告警（上抛即线索）")
}
