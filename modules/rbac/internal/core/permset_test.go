package core

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// cachePermCheckGate 缓存行为用例需 Cache 组件（sqlite 开箱形态 disabled
// 时降级直查——缓存行为无从断言，该形态 skip；降级路径的行为验证归
// 无缓存组件形态的直查行为覆盖）。
func cachePermCheckGate(t *testing.T) {
	t.Helper()
	if !config.Current().Data.Cache.Enabled {
		t.Skip("cache 未启用（sqlite 开箱形态）——缓存行为用例需 Cache 组件")
	}
}

// TestPermSetCacheAndInvalidate 权限集版本号缓存：库变更（绕过 dao 直改）后——缓存期读旧值（命中证据）、
// Invalidate 后读新值（失效证据）。
func TestPermSetCacheAndInvalidate(t *testing.T) {
	cachePermCheckGate(t)
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())

	// 收窄清理（防跨包并发测试的全表清互踩——仅清本用例种子）
	cleanup := func() {
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id = 301")
		db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title = 'permset-test')")
		db.Exec("DELETE FROM permissions WHERE path = '/admin/rbac/cache-probe'")
		db.Exec("DELETE FROM roles WHERE title = 'permset-test'")
	}
	cleanup()
	t.Cleanup(cleanup)
	// 自持迁移：本包用例需要 rbac 五表（包级 TestMain 不跑模块迁移——
	// internal 包不得 import 根包，表结构由本用例按 model 即 DDL 权威自建）
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{},
		&model.RbacUserPermission{}))

	role := &model.Role{Title: "permset-test", State: 1}
	require.NoError(t, dao.NewRole().Create(ctx, role))
	perm := &model.Permission{Type: attr.PermissionTypeAPI, Title: "缓存探针", Method: "GET", Path: "/admin/rbac/cache-probe", State: 1}
	require.NoError(t, dao.NewPermission().Create(ctx, perm))
	require.NoError(t, dao.NewRolePermission().Creates(ctx, []*model.RolePermission{{RoleID: role.ID, PermissionID: perm.ID}}))
	require.NoError(t, dao.NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{{UserID: 301, RoleID: role.ID}}))

	// 首读：回填缓存
	perms, err := PermSetOf(ctx, 301)
	require.NoError(t, err)
	require.Len(t, perms, 1, "首读应得 1 个权限点")

	// 绕过 dao 停用权限点（库已变）
	require.NoError(t, db.Model(&model.Permission{}).Where("id = ?", perm.ID).Update("state", 0).Error)

	// 缓存期：读旧值（命中证据）
	perms, err = PermSetOf(ctx, 301)
	require.NoError(t, err)
	assert.Len(t, perms, 1, "缓存命中期应返回旧权限集（库变更未失效）")

	// Invalidate（版本号 bump：全失效）
	require.NoError(t, InvalidatePermSet(ctx))

	// 失效后：直查新值
	perms, err = PermSetOf(ctx, 301)
	require.NoError(t, err)
	assert.Empty(t, perms, "失效后应直查得新权限集（停用点不参与）")

	// 失效后再读回填（新一轮缓存周期内稳定）
	perms, err = PermSetOf(ctx, 301)
	require.NoError(t, err)
	assert.Empty(t, perms, "新一轮缓存期内旧值稳定")
}

// TestInvalidatePermSetIdempotent 失效幂等（版本号 bump 重复执行不报错）。
func TestInvalidatePermSetIdempotent(t *testing.T) {
	cachePermCheckGate(t)
	require.NoError(t, InvalidatePermSet(t.Context()))
	require.NoError(t, InvalidatePermSet(t.Context()))
}
