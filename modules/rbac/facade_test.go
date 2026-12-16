package rbac

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
)

// TestFacadeReadOnlyContracts 跨模块只读出口：HasPermission（super 短路/
// 命中/未命中）+ RolesOfUser 形态（无 gorm model——编译期由 RoleBrief 保证）。
func TestFacadeReadOnlyContracts(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{},
		&model.RbacUserPermission{}))

	cleanup := func() {
		db.Exec("DELETE FROM rbac_user_permissions WHERE user_id IN (701, 702)")
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id IN (701, 702)")
		db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'facade-%')")
		db.Exec("DELETE FROM permissions WHERE path LIKE '/facade-test/%'")
		db.Exec("DELETE FROM roles WHERE title LIKE 'facade-%'")
	}
	cleanup()
	t.Cleanup(cleanup)

	// super 用保留名（短路语义判 title=="super"）；可能已被 SeedSuper 建
	super, err := dao.NewRole().FirstByTitle(ctx, "super")
	if err != nil {
		super = &model.Role{Title: "super", State: 1}
		require.NoError(t, dao.NewRole().Create(ctx, super))
	}
	viewer := &model.Role{Title: "facade-viewer", State: 1}
	require.NoError(t, dao.NewRole().Create(ctx, viewer))
	perm := &model.Permission{Type: attr.PermissionTypeAPI, Title: "f", Method: "GET", Path: "/facade-test/one", State: 1}
	require.NoError(t, dao.NewPermission().Create(ctx, perm))
	require.NoError(t, dao.NewRolePermission().Creates(ctx, []*model.RolePermission{{RoleID: viewer.ID, PermissionID: perm.ID}}))
	require.NoError(t, dao.NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{
		{UserID: 701, RoleID: super.ID},
		{UserID: 702, RoleID: viewer.ID},
	}))
	// super 绑定独立清理（保留名角色不删——SeedSuper 共享）
	t.Cleanup(func() {
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id = 701")
	})

	// HasPermission：super 短路 / 命中 / 未命中
	ok, err := Facade.HasPermission(ctx, 701, "GET", "/anything")
	require.NoError(t, err)
	assert.True(t, ok, "super 短路")

	ok, err = Facade.HasPermission(ctx, 702, "GET", "/facade-test/one")
	require.NoError(t, err)
	assert.True(t, ok, "命中权限点")

	ok, err = Facade.HasPermission(ctx, 702, "POST", "/facade-test/one")
	require.NoError(t, err)
	assert.False(t, ok, "method 不匹配")

	// RolesOfUser 形态
	roles, err := Facade.RolesOfUser(ctx, 702)
	require.NoError(t, err)
	require.Len(t, roles, 1)
	assert.Equal(t, "facade-viewer", roles[0].Title)
}
