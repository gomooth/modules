package adminapitest

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
)

// grantUserRoleWrite 给非 super 用户授予「换绑用户角色」端点的权限点（经守卫链
// 放行后，请求才触达控制器内的授权边界）。返回承载权限点的角色 id。
func grantUserRoleWrite(t *testing.T, userID uint, roleTitle string) uint {
	t.Helper()
	ctx := context.Background()
	role := &model.Role{Title: roleTitle, State: 1}
	require.NoError(t, dao.NewRole().Create(ctx, role))
	perm := &model.Permission{
		Type: attr.PermissionTypeAPI, Title: roleTitle + "-write",
		Method: http.MethodPut, Path: "/admin/rbac/roles/users/:userID", State: 1,
	}
	require.NoError(t, dao.NewPermission().Create(ctx, perm))
	require.NoError(t, dao.NewRolePermission().Creates(ctx, []*model.RolePermission{
		{RoleID: role.ID, PermissionID: perm.ID},
	}))
	require.NoError(t, dao.NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{
		{UserID: userID, RoleID: role.ID},
	}))
	_ = core.InvalidatePermSet(ctx)
	return role.ID
}

// seedBoundaryHTTP 守卫链种子（811=super、812=零绑定）+ 用户 812 持带换绑
// 权限点的 low 角色；另建 high 角色（812 未持有）。返回 low/high 的 id。
func seedBoundaryHTTP(t *testing.T, tag string) (low, high uint) {
	t.Helper()
	seedGuard(t)
	low = grantUserRoleWrite(t, 812, "httptest-boundary-"+tag+"-low")
	high = createRole(t, "httptest-boundary-"+tag+"-high")
	db, _ := global.Database().Get(dao.DBName())
	t.Cleanup(func() {
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id = 813")
		db.Exec("DELETE FROM role_permissions WHERE role_id IN (?, ?)", low, high)
		db.Exec("DELETE FROM permissions WHERE title = ?", "httptest-boundary-"+tag+"-low-write")
		db.Exec("DELETE FROM roles WHERE id IN (?, ?)", low, high)
		_ = core.InvalidatePermSet(context.Background())
	})
	return low, high
}

// TestReplaceUserRolesNonSuperCannotSelfEscalate 非 super 操作者给自己绑定
// 未持有的角色：守卫链放行（持换绑权限点）后，授权边界在控制器内拒绝，
// 且零变更。
func TestReplaceUserRolesNonSuperCannotSelfEscalate(t *testing.T) {
	low, high := seedBoundaryHTTP(t, "self")
	ensureAccountUsers(t, 812)

	code, body := Do(NewRouter(812), http.MethodPut, "/admin/rbac/roles/users/812", map[string]any{
		"roleIds": []uint{high},
	})
	assertBizError(t, code, body, http.StatusForbidden, ecode.RoleGrantExceedsActor.Code())

	ids, err := dao.NewRbacUserRole().RoleIDsOfUser(context.Background(), 812)
	require.NoError(t, err)
	assert.Equal(t, []uint{low}, ids, "拒绝时零变更：仍只持 low")
}

// TestReplaceUserRolesNonSuperCannotGrantSuper 非 super 操作者授 super：即便
// 持有换绑端点的权限点也拒绝。
func TestReplaceUserRolesNonSuperCannotGrantSuper(t *testing.T) {
	_, _ = seedBoundaryHTTP(t, "grant")
	ensureAccountUsers(t, 812, 813)

	code, body := Do(NewRouter(812), http.MethodPut, "/admin/rbac/roles/users/813", map[string]any{
		"roleIds": []uint{superID(t)},
	})
	assertBizError(t, code, body, http.StatusForbidden, ecode.RoleSuperPrivilegeRequired.Code())

	ids, err := dao.NewRbacUserRole().RoleIDsOfUser(context.Background(), 813)
	require.NoError(t, err)
	assert.Empty(t, ids, "拒绝时零变更")
}

// TestReplaceUserRolesAllowsRevokingUnheld 非 super 操作者可以收回自己未持有
// 的角色：收回不越界——授予范围只约束新增。
func TestReplaceUserRolesAllowsRevokingUnheld(t *testing.T) {
	_, high := seedBoundaryHTTP(t, "revoke")
	ctx := context.Background()
	require.NoError(t, dao.NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{{UserID: 813, RoleID: high}}))
	ensureAccountUsers(t, 812, 813)

	code, body := Do(NewRouter(812), http.MethodPut, "/admin/rbac/roles/users/813", map[string]any{
		"roleIds": []uint{},
	})
	require.Equal(t, http.StatusOK, code, "收回未持有角色应放行，body: %s", body)

	ids, err := dao.NewRbacUserRole().RoleIDsOfUser(ctx, 813)
	require.NoError(t, err)
	assert.Empty(t, ids, "813 的 high 已被收回")
}
