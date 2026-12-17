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

// TestFacadeUsersWithPermission 跨模块只读出口 UsersWithPermission：按权限点
// 反查持有用户 id——启用角色持有者与直授用户两路并集、去重升序；仅持 super
// 的账号不在结果里（全权是短路语义，不经权限点绑定放权）；无点命中返回空集。
func TestFacadeUsersWithPermission(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{},
		&model.RbacUserPermission{}))

	cleanup := func() {
		db.Exec("DELETE FROM rbac_user_permissions WHERE user_id IN (851, 852, 853)")
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id IN (851, 852, 853)")
		db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'facade-uwp-%')")
		db.Exec("DELETE FROM permissions WHERE path LIKE '/facade-uwp/%'")
		db.Exec("DELETE FROM roles WHERE title LIKE 'facade-uwp-%'")
	}
	cleanup()
	t.Cleanup(cleanup)

	super, err := dao.NewRole().FirstByTitle(ctx, "super")
	if err != nil {
		super = &model.Role{Title: "super", State: 1}
		require.NoError(t, dao.NewRole().Create(ctx, super))
	}
	reviewer := &model.Role{Title: "facade-uwp-reviewer", State: 1}
	require.NoError(t, dao.NewRole().Create(ctx, reviewer))
	perm := &model.Permission{Type: attr.PermissionTypeAPI, Title: "复核", Method: "PUT", Path: "/admin/facade-uwp/review", State: 1}
	require.NoError(t, dao.NewPermission().Create(ctx, perm))
	require.NoError(t, dao.NewRolePermission().Creates(ctx, []*model.RolePermission{{RoleID: reviewer.ID, PermissionID: perm.ID}}))
	// 852 直授插在 851 角色绑定之前：原始两路拼接为 [851, 852] 之外的顺序也能被排序归位
	require.NoError(t, dao.NewRbacUserPermission().Creates(ctx, []*model.RbacUserPermission{{UserID: 852, PermissionID: perm.ID}}))
	require.NoError(t, dao.NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{
		{UserID: 851, RoleID: reviewer.ID},
		{UserID: 853, RoleID: super.ID},
	}))

	got, err := Facade.UsersWithPermission(ctx, "PUT", "/admin/facade-uwp/review")
	require.NoError(t, err)
	assert.Equal(t, []uint{851, 852}, got, "启用角色持有者 + 直授用户，升序；仅持 super 的 853 不含")

	got, err = Facade.UsersWithPermission(ctx, "PUT", "/facade-uwp/review")
	require.NoError(t, err)
	assert.Equal(t, []uint{851, 852}, got, "去 /admin 前缀的域名隔离形态同结果")

	got, err = Facade.UsersWithPermission(ctx, "PUT", "/admin/facade-uwp/none")
	require.NoError(t, err)
	assert.NotNil(t, got)
	assert.Empty(t, got, "不存在的权限点返回空集（非 nil）")
}
