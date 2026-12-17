package adminapitest

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
)

// seedGuard 守卫链种子：用户 811 绑 super（守卫短路全权）；用户 812 零绑定
// （零权限——可登录，接口层面由守卫链拒）。
func seedGuard(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	cleanup := func() {
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id IN (811, 812)")
		db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title = 'httptest-guard-viewer')")
		db.Exec("DELETE FROM permissions WHERE title = 'httptest-guard-menus-read'")
		db.Exec("DELETE FROM roles WHERE title = 'httptest-guard-viewer'")
		_ = core.InvalidatePermSet(context.Background())
	}
	cleanup()
	t.Cleanup(func() {
		cleanup()
		registry.ResetForTest()
	})
	// 自持迁移：本包用例需要的表按 model 即 DDL 权威自建
	// （测试进程不跑模块迁移 BootHook；profile 的菜单树按 role_menus 绑定过滤）。
	require.NoError(t, db.AutoMigrate(
		&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{}, &model.RbacUserPermission{},
		&model.Menu{}, &model.RoleMenu{},
	))

	super, err := dao.NewRole().FirstByTitle(ctx, core.RoleSuper)
	if err != nil {
		super = &model.Role{Title: core.RoleSuper, State: 1}
		require.NoError(t, dao.NewRole().Create(ctx, super))
	}
	_, berr := dao.NewRbacUserRole().BindFirstOrCreate(ctx, 811, super.ID)
	require.NoError(t, berr)
}

// grantMenusRead 给用户 812 授 GET /admin/rbac/menus 权限点。
func grantMenusRead(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	viewer := &model.Role{Title: "httptest-guard-viewer", State: 1}
	require.NoError(t, dao.NewRole().Create(ctx, viewer))
	perm := &model.Permission{
		Type: attr.PermissionTypeAPI, Title: "httptest-guard-menus-read",
		Method: http.MethodGet, Path: "/admin/rbac/menus", State: 1,
	}
	require.NoError(t, dao.NewPermission().Create(ctx, perm))
	require.NoError(t, dao.NewRolePermission().Creates(ctx, []*model.RolePermission{
		{RoleID: viewer.ID, PermissionID: perm.ID},
	}))
	require.NoError(t, dao.NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{
		{UserID: 812, RoleID: viewer.ID},
	}))
	_ = core.InvalidatePermSet(ctx)
}

// TestGuardChainZeroPermissionForbidden 登录闸语义走 HTTP 链：零权限用户
// 可登录（DAO 层断言保留），登录后访问受保护路由被真实守卫链拒 403；
// 授予对应权限点后同路由 200；无注入用户 fail-secure 403。
func TestGuardChainZeroPermissionForbidden(t *testing.T) {
	seedGuard(t)
	// 守卫拒绝属设计性告警路径：捕获到缓冲断言留痕，用例输出保持干净
	logs := captureLogs(t)

	code, body := Do(NewRouter(812), http.MethodGet, "/admin/rbac/menus", nil)
	assert.Equal(t, http.StatusForbidden, code, "零权限用户应被拒 403，body: %s", body)
	assert.True(t, logHas(logs, "WARN", "permission check rejected"), "守卫拒绝须告警留痕")

	grantMenusRead(t)
	code, body = Do(NewRouter(812), http.MethodGet, "/admin/rbac/menus", nil)
	assert.Equal(t, http.StatusOK, code, "持有权限点后同路由应放行，body: %s", body)

	logs.Reset()
	code, body = Do(NewRouter(0), http.MethodGet, "/admin/rbac/menus", nil)
	assert.Equal(t, http.StatusForbidden, code, "无登录用户应 fail-secure 拒 403，body: %s", body)
	assert.True(t, logHas(logs, "WARN", "permission check rejected"), "无登录用户的 fail-secure 拒绝同须告警留痕")
}

// TestGuardChainSuperShortCircuit super 短路：绑定 super 的用户对未登记
// 权限点的路由也放行。
func TestGuardChainSuperShortCircuit(t *testing.T) {
	seedGuard(t)

	code, body := Do(NewRouter(811), http.MethodGet, "/admin/rbac/roles", nil)
	assert.Equal(t, http.StatusOK, code, "super 应短路放行，body: %s", body)
}
