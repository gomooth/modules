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
	// 自持迁移：本包用例需要 rbac 四表（包级 TestMain 不跑模块迁移——
	// internal 包不得 import 根包，表结构由本用例按 model 即 DDL 权威自建）
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{}))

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

	// RolesOfUser：101 → [A]；102 → [A, B]
	roles, err := NewRole().RolesOfUser(ctx, 101)
	require.NoError(t, err)
	assert.Len(t, roles, 1)

	roles, err = NewRole().RolesOfUser(ctx, 102)
	require.NoError(t, err)
	assert.Len(t, roles, 2)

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
