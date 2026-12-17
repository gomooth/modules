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

	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
)

// 直授 HTTP 用例的用户：811=super、812=非 super 操作者、813=目标用户、
// 814=不存在的目标用户。
const (
	directActorUser    = 812
	directTargetUser   = 813
	directMissingUser  = 814
	directPermTitlePre = "httptest-uperm-"
)

// userPermSeed 直授 HTTP 用例种子：权限点 held、free（无人持有）、viaRole（目标
// 用户经角色持有——直授列表不得混入）。
type userPermSeed struct {
	held, free, viaRole uint
}

// seedUserPermissionHTTP 守卫链种子（811=super、812=零绑定）+ 权限点 held/free/
// viaRole；目标用户 813 绑持 viaRole 的角色。
func seedUserPermissionHTTP(t *testing.T) userPermSeed {
	t.Helper()
	seedGuard(t)
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())

	newPerm := func(name string) *model.Permission {
		p := &model.Permission{
			Type: attr.PermissionTypeAPI, Title: directPermTitlePre + name,
			Method: http.MethodGet, Path: "/admin/rbac/httptest/uperm/" + name, State: 1,
		}
		require.NoError(t, dao.NewPermission().Create(ctx, p))
		return p
	}
	s := userPermSeed{held: newPerm("held").ID, free: newPerm("free").ID, viaRole: newPerm("via-role").ID}
	role := &model.Role{Title: directPermTitlePre + "role", State: 1}
	require.NoError(t, dao.NewRole().Create(ctx, role))
	require.NoError(t, dao.NewRolePermission().Creates(ctx, []*model.RolePermission{{RoleID: role.ID, PermissionID: s.viaRole}}))
	require.NoError(t, dao.NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{{UserID: directTargetUser, RoleID: role.ID}}))

	t.Cleanup(func() {
		db.Exec("DELETE FROM rbac_user_permissions WHERE user_id IN (811, 812, 813)")
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id = ? OR role_id = ?", directTargetUser, role.ID)
		db.Exec("DELETE FROM role_permissions WHERE role_id = ?", role.ID)
		db.Exec("DELETE FROM permissions WHERE title LIKE ?", directPermTitlePre+"%")
		db.Exec("DELETE FROM roles WHERE title LIKE ?", directPermTitlePre+"%")
		_ = core.InvalidatePermSet(context.Background())
	})
	_ = core.InvalidatePermSet(ctx)
	return s
}

// grantUserPermissionWrite 给非 super 用户授予直授两个端点的权限点（守卫链放行
// 后，请求才触达控制器内的授权边界），并让其角色持有 heldPerm（操作者持有它、
// 不持有其余权限点）。返回承载角色 id。
func grantUserPermissionWrite(t *testing.T, userID uint, roleTitle string, heldPerm uint) uint {
	t.Helper()
	ctx := context.Background()
	role := &model.Role{Title: roleTitle, State: 1}
	require.NoError(t, dao.NewRole().Create(ctx, role))
	get := &model.Permission{
		Type: attr.PermissionTypeAPI, Title: roleTitle + "-read",
		Method: http.MethodGet, Path: "/admin/rbac/roles/users/:userID/permissions", State: 1,
	}
	put := &model.Permission{
		Type: attr.PermissionTypeAPI, Title: roleTitle + "-write",
		Method: http.MethodPut, Path: "/admin/rbac/roles/users/:userID/permissions", State: 1,
	}
	require.NoError(t, dao.NewPermission().Create(ctx, get))
	require.NoError(t, dao.NewPermission().Create(ctx, put))
	require.NoError(t, dao.NewRolePermission().Creates(ctx, []*model.RolePermission{
		{RoleID: role.ID, PermissionID: get.ID},
		{RoleID: role.ID, PermissionID: put.ID},
		{RoleID: role.ID, PermissionID: heldPerm},
	}))
	require.NoError(t, dao.NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{{UserID: userID, RoleID: role.ID}}))
	db, _ := global.Database().Get(dao.DBName())
	t.Cleanup(func() {
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id = ? AND role_id = ?", userID, role.ID)
		db.Exec("DELETE FROM role_permissions WHERE role_id = ?", role.ID)
		db.Exec("DELETE FROM permissions WHERE id IN (?, ?)", get.ID, put.ID)
		db.Exec("DELETE FROM roles WHERE id = ?", role.ID)
		_ = core.InvalidatePermSet(context.Background())
	})
	_ = core.InvalidatePermSet(ctx)
	return role.ID
}

// userPermissionsPath 直授端点路径。
func userPermissionsPath(userID uint) string {
	return fmt.Sprintf("/admin/rbac/roles/users/%d/permissions", userID)
}

// directGrantIDsOf 用户直授集（升序；落库结果的独立口径，不经 HTTP）。
func directGrantIDsOf(t *testing.T, userID uint) []uint {
	t.Helper()
	ids, err := dao.NewRbacUserPermission().PermissionIDsOfUser(context.Background(), userID)
	require.NoError(t, err)
	return ids
}

// userPermissionIDsOfBody 解析 GET 直授列表响应体，返回权限点 id 序列。
func userPermissionIDsOfBody(t *testing.T, body string) []uint {
	t.Helper()
	var list []struct {
		ID uint `json:"id"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &list), "body: %s", body)
	ids := make([]uint, 0, len(list))
	for _, item := range list {
		ids = append(ids, item.ID)
	}
	return ids
}

// TestUserPermissionEndpoints 直授端点：GET 空集为 []；PUT 200；GET 回读升序且
// 仅直授集（经角色获得的权限点不混入）；PUT 同体 200；`{"permissionIds":[0]}`
// → 400；目标用户不存在 → 404 101018（GET/PUT 同）；清空放行。
func TestUserPermissionEndpoints(t *testing.T) {
	s := seedUserPermissionHTTP(t)
	ensureAccountUsers(t, 811, directTargetUser)
	r := NewRouter(811)
	path := userPermissionsPath(directTargetUser)

	// 目标用户经角色持有 viaRole：直授列表为空（不混入）
	code, body := Do(r, http.MethodGet, path, nil)
	require.Equal(t, http.StatusOK, code, "GET 应 200，body: %s", body)
	assert.JSONEq(t, `[]`, body, "空集应为空数组")

	// 乱序提交 → 200
	code, body = Do(r, http.MethodPut, path, map[string]any{
		"permissionIds": []uint{s.free, s.held},
	})
	require.Equal(t, http.StatusOK, code, "PUT 应 200，body: %s", body)
	assert.Equal(t, []uint{s.held, s.free}, directGrantIDsOf(t, directTargetUser), "落库为直授集")

	// GET 回读：升序、仅直授集（viaRole 不在内）
	code, body = Do(r, http.MethodGet, path, nil)
	require.Equal(t, http.StatusOK, code, "GET 应 200，body: %s", body)
	assert.Equal(t, []uint{s.held, s.free}, userPermissionIDsOfBody(t, body), "仅直授集、升序")

	// PUT 同体（回读体原样提交）→ 200
	code, body = Do(r, http.MethodPut, path, map[string]any{
		"permissionIds": []uint{s.held, s.free},
	})
	require.Equal(t, http.StatusOK, code, "同体 PUT 应 200，body: %s", body)

	// id 为 0 → 400（请求校验）
	code, body = Do(r, http.MethodPut, path, map[string]any{"permissionIds": []uint{0}})
	assertBizError(t, code, body, http.StatusBadRequest, xcode.RequestParamError.Code())
	assert.Equal(t, []uint{s.held, s.free}, directGrantIDsOf(t, directTargetUser), "校验拒绝零变更")

	// 目标用户不存在 → 404 101018（GET/PUT 同；资源不存在类统一 404）
	code, body = Do(r, http.MethodPut, userPermissionsPath(directMissingUser), map[string]any{
		"permissionIds": []uint{s.held},
	})
	assertBizError(t, code, body, http.StatusNotFound, ecode.RbacUserNotFound.Code())
	code, body = Do(r, http.MethodGet, userPermissionsPath(directMissingUser), nil)
	assertBizError(t, code, body, http.StatusNotFound, ecode.RbacUserNotFound.Code())
	assert.Equal(t, []uint{s.held, s.free}, directGrantIDsOf(t, directTargetUser), "不存在用户不触碰他人直授")

	// 清空放行
	code, body = Do(r, http.MethodPut, path, map[string]any{"permissionIds": []uint{}})
	require.Equal(t, http.StatusOK, code, "清空应 200，body: %s", body)
	assert.Empty(t, directGrantIDsOf(t, directTargetUser))
	code, body = Do(r, http.MethodGet, path, nil)
	require.Equal(t, http.StatusOK, code, "GET 应 200，body: %s", body)
	assert.JSONEq(t, `[]`, body)
}

// TestReplaceUserPermissionsNonSuperCannotEscalate 非 super 操作者（持两端点权限
// 点、持有 held）新增自身未持有的权限点：守卫链放行后，授权边界拒绝且零变更；
// 收回未持有的权限点放行；授自己持有的权限点放行。
func TestReplaceUserPermissionsNonSuperCannotEscalate(t *testing.T) {
	s := seedUserPermissionHTTP(t)
	grantUserPermissionWrite(t, directActorUser, directPermTitlePre+"low", s.held)
	ensureAccountUsers(t, 811, directActorUser, directTargetUser)
	ctx := context.Background()
	// super 给目标直授 [held, free]（viaRole 留作「未持有且未直授」的新增项）
	require.NoError(t, dao.NewRbacUserPermission().ReplaceUserPermissionsGuarded(ctx, 811, directTargetUser,
		[]uint{s.held, s.free}, core.RoleSuper))

	r := NewRouter(directActorUser)
	path := userPermissionsPath(directTargetUser)

	// 新增未持有的 viaRole（其余保持）：拒绝且零变更
	code, body := Do(r, http.MethodPut, path, map[string]any{
		"permissionIds": []uint{s.held, s.free, s.viaRole},
	})
	assertBizError(t, code, body, http.StatusForbidden, ecode.AuthorizationExceedsActor.Code())
	assert.Equal(t, []uint{s.held, s.free}, directGrantIDsOf(t, directTargetUser), "拒绝时零变更")

	// 收回未持有的 free（提交 [held]）：放行
	code, body = Do(r, http.MethodPut, path, map[string]any{"permissionIds": []uint{s.held}})
	require.Equal(t, http.StatusOK, code, "收回未持有权限点应放行，body: %s", body)
	assert.Equal(t, []uint{s.held}, directGrantIDsOf(t, directTargetUser))

	// 清空后授自己持有的 held：放行
	code, body = Do(r, http.MethodPut, path, map[string]any{"permissionIds": []uint{}})
	require.Equal(t, http.StatusOK, code, "清空应放行，body: %s", body)
	code, body = Do(r, http.MethodPut, path, map[string]any{"permissionIds": []uint{s.held}})
	require.Equal(t, http.StatusOK, code, "授自己持有的权限点应放行，body: %s", body)
	assert.Equal(t, []uint{s.held}, directGrantIDsOf(t, directTargetUser))
}

// TestReplaceUserPermissionsNonSuperCannotTouchSuper 非 super 操作者对 super 持有
// 人直授（即便只授自己持有的权限点）：拒绝且零变更。
func TestReplaceUserPermissionsNonSuperCannotTouchSuper(t *testing.T) {
	s := seedUserPermissionHTTP(t)
	grantUserPermissionWrite(t, directActorUser, directPermTitlePre+"low2", s.held)
	ensureAccountUsers(t, 811, directActorUser)

	code, body := Do(NewRouter(directActorUser), http.MethodPut, userPermissionsPath(811), map[string]any{
		"permissionIds": []uint{s.held},
	})
	assertBizError(t, code, body, http.StatusForbidden, ecode.RoleSuperPrivilegeRequired.Code())
	assert.Empty(t, directGrantIDsOf(t, 811), "拒绝时零变更")
}

// TestDirectGrantSatisfiesPermCheck 直授并入授权集：用户经直授获得权限点后，
// 守卫链按该权限点放行（直授前 403、直授后 200）——直授不经任何角色。
func TestDirectGrantSatisfiesPermCheck(t *testing.T) {
	seedUserPermissionHTTP(t)
	ctx := context.Background()
	ensureAccountUsers(t, directTargetUser)
	path := userPermissionsPath(directTargetUser)
	// 守卫拒绝属设计性告警路径：捕获到缓冲断言留痕，用例输出保持干净
	logs := captureLogs(t)

	// 直授前：目标用户未持有该端点权限点（经角色持有的 viaRole 是另一端点），
	// 守卫链拒
	code, body := Do(NewRouter(directTargetUser), http.MethodGet, path, nil)
	assert.Equal(t, http.StatusForbidden, code, "直授前应被守卫链拒 403，body: %s", body)
	assert.True(t, logHas(logs, "WARN", "permission check rejected"), "守卫拒绝须告警留痕")

	// super 直授 GET 直授列表端点的权限点（经 service 写路径——缓存随之失效）
	get := &model.Permission{
		Type: attr.PermissionTypeAPI, Title: directPermTitlePre + "self-read",
		Method: http.MethodGet, Path: "/admin/rbac/roles/users/:userID/permissions", State: 1,
	}
	require.NoError(t, dao.NewPermission().Create(ctx, get))
	t.Cleanup(func() {
		db, _ := global.Database().Get(dao.DBName())
		db.Exec("DELETE FROM permissions WHERE id = ?", get.ID)
		_ = core.InvalidatePermSet(context.Background())
	})
	code, body = Do(NewRouter(811), http.MethodPut, path, map[string]any{"permissionIds": []uint{get.ID}})
	require.Equal(t, http.StatusOK, code, "super 直授应 200，body: %s", body)

	// 直授后：同一请求凭直授的权限点通过守卫链并直达控制器
	code, body = Do(NewRouter(directTargetUser), http.MethodGet, path, nil)
	require.Equal(t, http.StatusOK, code, "直授后应放行 200，body: %s", body)
	assert.Equal(t, []uint{get.ID}, userPermissionIDsOfBody(t, body))
	assert.Equal(t, []uint{get.ID}, directGrantIDsOf(t, directTargetUser))
}
