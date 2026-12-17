package adminapitest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gomooth/xerror/xcode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
)

// authzHTTPSeed 角色授权 HTTP 用例种子：角色 R；菜单 目录 D、页面 P（入口权限点
// E）、页面 P2（无入口）；权限点 E、X、Y。
type authzHTTPSeed struct {
	role                     uint
	dir, page, entrylessPage uint
	entry, permX, permY      uint
}

// seedAuthorizationHTTP 守卫链种子（811=super）+ 角色授权用例的角色/菜单/权限点。
func seedAuthorizationHTTP(t *testing.T) authzHTTPSeed {
	t.Helper()
	seedGuard(t)
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Menu{}, &model.RoleMenu{}))

	role := &model.Role{Title: "httptest-authz-role", State: 1}
	require.NoError(t, dao.NewRole().Create(ctx, role))
	dir := &model.Menu{Title: "httptest-authz-dir", Type: attr.MenuTypeDirectory, State: 1}
	page := &model.Menu{Title: "httptest-authz-page", Type: attr.MenuTypePage, Path: "/httptest/authz/page", State: 1}
	entryless := &model.Menu{Title: "httptest-authz-entryless", Type: attr.MenuTypePage, Path: "/httptest/authz/entryless", State: 1}
	require.NoError(t, dao.NewMenu().Create(ctx, dir))
	require.NoError(t, dao.NewMenu().Create(ctx, page))
	require.NoError(t, dao.NewMenu().Create(ctx, entryless))
	entry := &model.Permission{Type: attr.PermissionTypeAPI, Title: "httptest-authz-entry", Method: "GET", Path: "/admin/rbac/httptest/authz/entry", State: 1}
	permX := &model.Permission{Type: attr.PermissionTypeAPI, Title: "httptest-authz-x", Method: "GET", Path: "/admin/rbac/httptest/authz/x", State: 1}
	permY := &model.Permission{Type: attr.PermissionTypeAPI, Title: "httptest-authz-y", Method: "POST", Path: "/admin/rbac/httptest/authz/y", State: 1}
	require.NoError(t, dao.NewPermission().Create(ctx, entry))
	require.NoError(t, dao.NewPermission().Create(ctx, permX))
	require.NoError(t, dao.NewPermission().Create(ctx, permY))
	page.PermissionID = entry.ID
	require.NoError(t, dao.NewMenu().Save(ctx, page))

	s := authzHTTPSeed{
		role: role.ID,
		dir:  dir.ID, page: page.ID, entrylessPage: entryless.ID,
		entry: entry.ID, permX: permX.ID, permY: permY.ID,
	}
	// 清库同时 bump 版本（缓存键按版本号派生，删表不失效缓存）
	t.Cleanup(func() {
		db.Exec("DELETE FROM role_menus WHERE role_id = ?", s.role)
		db.Exec("DELETE FROM role_permissions WHERE role_id = ?", s.role)
		db.Exec("DELETE FROM menus WHERE id IN (?, ?, ?)", s.dir, s.page, s.entrylessPage)
		db.Exec("DELETE FROM permissions WHERE id IN (?, ?, ?)", s.entry, s.permX, s.permY)
		db.Exec("DELETE FROM roles WHERE id = ?", s.role)
		_ = core.InvalidatePermSet(context.Background())
	})
	return s
}

// grantRoleAuthorizationWrite 给非 super 用户授予「角色授权替换」端点的权限点，
// 并让其角色持有 heldPerm（操作者持有它、不持有其余权限点）。返回承载角色 id。
func grantRoleAuthorizationWrite(t *testing.T, userID uint, roleTitle string, heldPerm uint) uint {
	t.Helper()
	ctx := context.Background()
	role := &model.Role{Title: roleTitle, State: 1}
	require.NoError(t, dao.NewRole().Create(ctx, role))
	perm := &model.Permission{
		Type: attr.PermissionTypeAPI, Title: roleTitle + "-write",
		Method: http.MethodPut, Path: "/admin/rbac/roles/:id/authorization", State: 1,
	}
	require.NoError(t, dao.NewPermission().Create(ctx, perm))
	require.NoError(t, dao.NewRolePermission().Creates(ctx, []*model.RolePermission{
		{RoleID: role.ID, PermissionID: perm.ID},
		{RoleID: role.ID, PermissionID: heldPerm},
	}))
	require.NoError(t, dao.NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{
		{UserID: userID, RoleID: role.ID},
	}))
	db, _ := global.Database().Get(dao.DBName())
	t.Cleanup(func() {
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id = ? AND role_id = ?", userID, role.ID)
		db.Exec("DELETE FROM role_permissions WHERE role_id = ?", role.ID)
		db.Exec("DELETE FROM permissions WHERE id = ?", perm.ID)
		db.Exec("DELETE FROM roles WHERE id = ?", role.ID)
		_ = core.InvalidatePermSet(context.Background())
	})
	_ = core.InvalidatePermSet(ctx)
	return role.ID
}

// authorizationPath 角色授权端点路径。
func authorizationPath(roleID uint) string {
	return fmt.Sprintf("/admin/rbac/roles/%d/authorization", roleID)
}

// authorizationOfRole 角色授权快照直查（落库结果的独立口径，不经 HTTP）。
func authorizationOfRole(t *testing.T, roleID uint) dao.AuthorizationSnapshot {
	t.Helper()
	snapshot, err := dao.NewRoleAuthorization().AuthorizationOfRole(context.Background(), roleID)
	require.NoError(t, err)
	return snapshot
}

// TestAuthorizationEndpoints 角色授权合并接口：PUT 200；GET 200 且 menuIds/
// permissionIds 升序；PUT 同体 200；id 为 0 → 400；旧的四个分配端点下线（404）。
func TestAuthorizationEndpoints(t *testing.T) {
	s := seedAuthorizationHTTP(t)
	r := NewRouter(811)
	path := authorizationPath(s.role)

	// 未授权的角色：空集序列化为空数组而非 null
	code, body := Do(r, http.MethodGet, path, nil)
	require.Equal(t, http.StatusOK, code, "GET 应 200，body: %s", body)
	assert.JSONEq(t, `{"menuIds":[],"permissionIds":[]}`, body, "空集应为空数组")

	// 乱序提交 → 200
	code, body = Do(r, http.MethodPut, path, map[string]any{
		"menuIds": []uint{s.page, s.dir}, "permissionIds": []uint{s.permX, s.entry},
	})
	require.Equal(t, http.StatusOK, code, "PUT 应 200，body: %s", body)

	// PUT 后 GET → 200 且升序
	code, body = Do(r, http.MethodGet, path, nil)
	require.Equal(t, http.StatusOK, code, "GET 应 200，body: %s", body)
	var got struct {
		MenuIDs       []uint `json:"menuIds"`
		PermissionIDs []uint `json:"permissionIds"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &got), "body: %s", body)
	assert.Equal(t, []uint{s.dir, s.page}, got.MenuIDs, "menuIds 升序")
	assert.Equal(t, []uint{s.entry, s.permX}, got.PermissionIDs, "permissionIds 升序")

	// PUT 同体（回读体原样提交）→ 200
	code, body = Do(r, http.MethodPut, path, got)
	require.Equal(t, http.StatusOK, code, "同体 PUT 应 200，body: %s", body)

	// id 为 0 → 400（请求校验）
	code, body = Do(r, http.MethodPut, path, map[string]any{"menuIds": []uint{0}})
	assertBizError(t, code, body, http.StatusBadRequest, xcode.RequestParamError.Code())

	// 旧的分配端点下线 → 404
	for _, old := range []struct{ method, path string }{
		{http.MethodGet, fmt.Sprintf("/admin/rbac/roles/%d/permissions", s.role)},
		{http.MethodPut, fmt.Sprintf("/admin/rbac/roles/%d/permissions", s.role)},
		{http.MethodGet, fmt.Sprintf("/admin/rbac/menus/%d/role-menus", s.page)},
		{http.MethodPut, fmt.Sprintf("/admin/rbac/menus/%d/role-menus", s.page)},
	} {
		code, body = Do(r, old.method, old.path, map[string]any{"menuIds": []uint{}, "permissionIds": []uint{}})
		assert.Equal(t, http.StatusNotFound, code, "旧端点 %s %s 应 404，body: %s", old.method, old.path, body)
	}
}

// TestAuthorizationReferencesNotFound 引用不存在的菜单/权限点：资源不存在类
// 业务码（101008/101003）经真实响应链映射 404，且零变更。
func TestAuthorizationReferencesNotFound(t *testing.T) {
	s := seedAuthorizationHTTP(t)
	r := NewRouter(811)
	path := authorizationPath(s.role)

	code, body := Do(r, http.MethodPut, path, map[string]any{
		"menuIds": []uint{99999}, "permissionIds": []uint{s.permX},
	})
	assertBizError(t, code, body, http.StatusNotFound, ecode.MenusNotFound.Code())

	code, body = Do(r, http.MethodPut, path, map[string]any{
		"menuIds": []uint{s.dir}, "permissionIds": []uint{s.permX, 99999},
	})
	assertBizError(t, code, body, http.StatusNotFound, ecode.PermissionsNotFound.Code())

	snapshot := authorizationOfRole(t, s.role)
	assert.Empty(t, snapshot.MenuIDs, "拒绝时零变更")
	assert.Empty(t, snapshot.PermissionIDs, "拒绝时零变更")
}

// TestReplaceAuthorizationNonSuperCannotEscalate 非 super 操作者（持授权替换端点
// 的权限点、持有 X）新增自身未持有的权限点：守卫链放行后，授权边界拒绝且
// 零变更；授自己持有的权限点放行。
func TestReplaceAuthorizationNonSuperCannotEscalate(t *testing.T) {
	s := seedAuthorizationHTTP(t)
	grantRoleAuthorizationWrite(t, 812, "httptest-authz-low", s.permX)
	r := NewRouter(812)
	path := authorizationPath(s.role)

	code, body := Do(r, http.MethodPut, path, map[string]any{
		"menuIds": []uint{s.dir}, "permissionIds": []uint{s.permX, s.permY},
	})
	assertBizError(t, code, body, http.StatusForbidden, ecode.AuthorizationExceedsActor.Code())
	snapshot := authorizationOfRole(t, s.role)
	assert.Empty(t, snapshot.MenuIDs, "拒绝时零变更")
	assert.Empty(t, snapshot.PermissionIDs, "拒绝时零变更")

	code, body = Do(r, http.MethodPut, path, map[string]any{
		"menuIds": []uint{s.dir}, "permissionIds": []uint{s.permX},
	})
	require.Equal(t, http.StatusOK, code, "授自己持有的权限点应放行，body: %s", body)
	snapshot = authorizationOfRole(t, s.role)
	assert.Equal(t, []uint{s.permX}, snapshot.PermissionIDs)
}

// cacheGate 缓存行为用例需 Cache 组件（sqlite 开箱形态 disabled 时角色集缓存
// 降级直查——投毒无从成立，该形态 skip；与 core/menus 包同款，本包自持）。
func cacheGate(t *testing.T) {
	t.Helper()
	if !config.Current().Data.Cache.Enabled {
		t.Skip("cache 未启用（sqlite 开箱形态）——缓存行为用例需 Cache 组件")
	}
}

// TestAuthorizationBoundaryIgnoresCache 授权边界直查库、不吃角色集缓存：操作者
// 的角色集缓存被写成持 super（库内绑定已收回且未失效），守卫链按缓存短路放行，
// 新增未持有权限点仍被授权边界拒绝。
func TestAuthorizationBoundaryIgnoresCache(t *testing.T) {
	cacheGate(t)
	s := seedAuthorizationHTTP(t)
	ctx := context.Background()
	super := superID(t)

	// 操作者 812 一度绑定 super：角色集缓存回填为「持 super」
	_, err := dao.NewRbacUserRole().BindFirstOrCreate(ctx, 812, super)
	require.NoError(t, err)
	roles, err := core.RolesOfUserCached(ctx, 812)
	require.NoError(t, err)
	require.Len(t, roles, 1, "缓存回填：812 持 super")

	// 库内收回 super 绑定（绕过失效——缓存仍称 812 为 super）
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.Where("user_id = ? AND role_id = ?", 812, super).Delete(&model.RbacUserRole{}).Error)
	// 独立读验证（不经 dao 判定路径）：812 对保留角色的活绑定已为零行
	var superBindings int64
	require.NoError(t, db.WithContext(ctx).Model(&model.RbacUserRole{}).
		Joins("JOIN roles ON roles.id = rbac_user_roles.role_id AND roles.title = ? AND roles.deleted_at IS NULL", core.RoleSuper).
		Where("rbac_user_roles.user_id = ?", 812).
		Count(&superBindings).Error)
	require.Zero(t, superBindings, "库内 812 已非 super")

	// 命中证据：守卫链按缓存短路放行（812 无任何权限点）
	code, body := Do(NewRouter(812), http.MethodGet, "/admin/rbac/roles", nil)
	require.Equal(t, http.StatusOK, code, "缓存投毒后守卫链应把 812 当 super 放行，body: %s", body)

	// 授权边界按库判定：新增未持有权限点仍拒
	code, body = Do(NewRouter(812), http.MethodPut, authorizationPath(s.role), map[string]any{
		"menuIds": []uint{s.dir}, "permissionIds": []uint{s.permY},
	})
	assertBizError(t, code, body, http.StatusForbidden, ecode.AuthorizationExceedsActor.Code())
	snapshot := authorizationOfRole(t, s.role)
	assert.Empty(t, snapshot.MenuIDs, "拒绝时零变更")
	assert.Empty(t, snapshot.PermissionIDs, "拒绝时零变更")
}
