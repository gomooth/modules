package dao

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/model"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// TestRbacJoinSemantics 用户→角色→权限 join 语义（校验件与缓存的数据底座）：
// 两角色两权限的归属对拍 + UserIDsOfRole 扇出查询（缓存失效用）。
func TestRbacJoinSemantics(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())

	// 收窄清理（防跨包并发测试的全表清互踩——仅清本用例种子）
	cleanup := func() {
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id IN (101, 102)")
		db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'dao-test-%')")
		db.Exec("DELETE FROM permissions WHERE path LIKE '/admin/rbac/dao-test/%'")
		db.Exec("DELETE FROM roles WHERE title LIKE 'dao-test-%'")
	}
	cleanup()
	t.Cleanup(cleanup)
	// 自持迁移：本包用例需要 rbac 五表（包级 TestMain 不跑模块迁移——
	// internal 包不得 import 根包，表结构由本用例按 model 即 DDL 权威自建）
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{},
		&model.RbacUserPermission{}))

	// 种子：角色 A（perm1/perm2）、角色 B（perm2/perm3）；用户 101 持 A、
	// 用户 102 持 A+B
	roleA := &model.Role{Title: "dao-test-a", State: 1}
	roleB := &model.Role{Title: "dao-test-b", State: 1}
	require.NoError(t, NewRole().Create(ctx, roleA))
	require.NoError(t, NewRole().Create(ctx, roleB))

	perm1 := &model.Permission{Type: attr.PermissionTypeAPI, Title: "p1", Method: "GET", Path: "/admin/rbac/dao-test/one", State: 1}
	perm2 := &model.Permission{Type: attr.PermissionTypeAPI, Title: "p2", Method: "GET", Path: "/admin/rbac/dao-test/two", State: 1}
	perm3 := &model.Permission{Type: attr.PermissionTypeAPI, Title: "p3", Method: "POST", Path: "/admin/rbac/dao-test/three", State: 1}
	require.NoError(t, NewPermission().Create(ctx, perm1))
	require.NoError(t, NewPermission().Create(ctx, perm2))
	require.NoError(t, NewPermission().Create(ctx, perm3))

	require.NoError(t, NewRolePermission().Creates(ctx, []*model.RolePermission{
		{RoleID: roleA.ID, PermissionID: perm1.ID},
		{RoleID: roleA.ID, PermissionID: perm2.ID},
		{RoleID: roleB.ID, PermissionID: perm2.ID},
		{RoleID: roleB.ID, PermissionID: perm3.ID},
	}))

	require.NoError(t, NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{
		{UserID: 101, RoleID: roleA.ID},
		{UserID: 102, RoleID: roleA.ID},
		{UserID: 102, RoleID: roleB.ID},
	}))

	// PermissionsOfUser：用户 101 → perm1+perm2（经角色 A）；102 → 全三个
	perms, err := NewPermission().PermissionsOfUser(ctx, 101)
	require.NoError(t, err)
	assert.Len(t, perms, 2, "用户 101 经角色 A 应得 2 个权限点")

	perms, err = NewPermission().PermissionsOfUser(ctx, 102)
	require.NoError(t, err)
	assert.Len(t, perms, 3, "用户 102 经角色 A+B 应得 3 个权限点（perm2 去重）")

	// RolesOfUser：101 → [A]；102 → [A, B]（角色按 id 升序）
	roles, err := NewRole().RolesOfUser(ctx, 101)
	require.NoError(t, err)
	assert.Len(t, roles, 1)

	roles, err = NewRole().RolesOfUser(ctx, 102)
	require.NoError(t, err)
	if assert.Len(t, roles, 2) {
		assert.Equal(t, []uint{roleA.ID, roleB.ID}, []uint{roles[0].ID, roles[1].ID}, "角色按 id 升序")
	}

	// UserIDsOfRole：角色 A → [101, 102]（失效扇出）
	ids, err := NewRbacUserRole().UserIDsOfRole(ctx, roleA.ID)
	require.NoError(t, err)
	assert.ElementsMatch(t, []uint{101, 102}, ids, "角色 A 的持有者扇出查询")

	// 无绑定用户 → 空集非错误
	perms, err = NewPermission().PermissionsOfUser(ctx, 999)
	require.NoError(t, err)
	assert.Empty(t, perms, "无绑定用户应得空权限集")

	// 停用角色不参与授权（State 语义）：停用角色 B 后 102 的权限集缩为 2
	require.NoError(t, db.Model(&model.Role{}).Where("id = ?", roleB.ID).Update("state", 0).Error)
	perms, err = NewPermission().PermissionsOfUser(ctx, 102)
	require.NoError(t, err)
	assert.Len(t, perms, 2, "停用角色 B 后用户 102 权限集应缩为角色 A 的 2 个")
}

// permissionIDs 权限点集的 id 序列（保持返回顺序）。
func permissionIDs(perms []model.Permission) []uint {
	ids := make([]uint, 0, len(perms))
	for _, p := range perms {
		ids = append(ids, p.ID)
	}
	return ids
}

// TestPermissionsOfUserUnion 用户权限集 = 角色路径 ∪ 直授：DISTINCT 去重；仅启用
// 权限点参与授权（直授已停用权限点不滑入）；软删直授不计入；按 id 升序（缓存
// 载荷稳定）。
func TestPermissionsOfUserUnion(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())

	cleanup := func() {
		db.Exec("DELETE FROM rbac_user_permissions WHERE user_id IN (121, 122)")
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id IN (121, 122)")
		db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'dao-union-%')")
		db.Exec("DELETE FROM permissions WHERE path LIKE '/admin/rbac/dao-union/%'")
		db.Exec("DELETE FROM roles WHERE title LIKE 'dao-union-%'")
	}
	cleanup()
	t.Cleanup(cleanup)
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{},
		&model.RbacUserPermission{}))

	role := &model.Role{Title: "dao-union-r", State: 1}
	require.NoError(t, NewRole().Create(ctx, role))
	perm1 := &model.Permission{Type: attr.PermissionTypeAPI, Title: "u1", Method: "GET", Path: "/admin/rbac/dao-union/one", State: 1}
	perm2 := &model.Permission{Type: attr.PermissionTypeAPI, Title: "u2", Method: "GET", Path: "/admin/rbac/dao-union/two", State: 1}
	perm3 := &model.Permission{Type: attr.PermissionTypeAPI, Title: "u3", Method: "GET", Path: "/admin/rbac/dao-union/three", State: 0}
	perm4 := &model.Permission{Type: attr.PermissionTypeAPI, Title: "u4", Method: "GET", Path: "/admin/rbac/dao-union/four", State: 1}
	for _, p := range []*model.Permission{perm1, perm2, perm3, perm4} {
		require.NoError(t, NewPermission().Create(ctx, p))
	}
	// 用户 121 经角色得 perm1；直授 perm4、perm3（已停用）、perm2（提交乱序）
	require.NoError(t, NewRolePermission().Creates(ctx, []*model.RolePermission{{RoleID: role.ID, PermissionID: perm1.ID}}))
	require.NoError(t, NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{{UserID: 121, RoleID: role.ID}}))
	require.NoError(t, NewRbacUserPermission().Creates(ctx, []*model.RbacUserPermission{
		{UserID: 121, PermissionID: perm4.ID},
		{UserID: 121, PermissionID: perm3.ID},
		{UserID: 121, PermissionID: perm2.ID},
	}))
	// perm4 的直授随后软删
	require.NoError(t, db.Where("user_id = ? AND permission_id = ?", 121, perm4.ID).
		Delete(&model.RbacUserPermission{}).Error)

	perms, err := NewPermission().PermissionsOfUser(ctx, 121)
	require.NoError(t, err)
	assert.Equal(t, []uint{perm1.ID, perm2.ID}, permissionIDs(perms),
		"角色路径 ∪ 直授；停用权限点与软删直授不计入；按 id 升序")

	// 再直授 perm1（与角色路径重叠）：去重后仍 2 个
	require.NoError(t, NewRbacUserPermission().Creates(ctx, []*model.RbacUserPermission{
		{UserID: 121, PermissionID: perm1.ID},
	}))
	perms, err = NewPermission().PermissionsOfUser(ctx, 121)
	require.NoError(t, err)
	assert.Equal(t, []uint{perm1.ID, perm2.ID}, permissionIDs(perms), "重叠权限点去重")

	// 仅直授、无角色的用户同样获得授权
	require.NoError(t, NewRbacUserPermission().Creates(ctx, []*model.RbacUserPermission{
		{UserID: 122, PermissionID: perm2.ID},
	}))
	perms, err = NewPermission().PermissionsOfUser(ctx, 122)
	require.NoError(t, err)
	assert.Equal(t, []uint{perm2.ID}, permissionIDs(perms), "无角色用户凭直授获得权限点")

	// 停用角色后角色路径权限点消失、直授保留
	require.NoError(t, db.Model(&model.Role{}).Where("id = ?", role.ID).Update("state", 0).Error)
	perms, err = NewPermission().PermissionsOfUser(ctx, 121)
	require.NoError(t, err)
	assert.Equal(t, []uint{perm1.ID, perm2.ID}, permissionIDs(perms), "停用角色后仅剩直授（perm1 经直授仍在），仍升序")
}
