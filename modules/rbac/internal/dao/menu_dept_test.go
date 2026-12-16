package dao

import (
	"bytes"
	"context"
	"log"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm/logger"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/model"
)

// seedMenuDept 菜单/部门种子：
// 菜单树 m1(目录) > m2(页面,角色A) + m3(页面,角色B)；部门树 d1 > d11 > d111；
// 用户 801 持角色 A；用户 802 绑定部门 d11（主部门）。
func seedMenuDept(t *testing.T) (roleAID uint) {
	t.Helper()
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())
	require.NoError(t, db.AutoMigrate(
		&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{},
		&model.Menu{}, &model.RoleMenu{}, &model.Department{}, &model.UserDepartment{}, &model.RoleDepartment{},
	))
	// 收窄清理：按本用例起步后的 id 段清理（覆盖种子与用例体内新建的行），
	// 不触碰其他用例的菜单/部门数据；绑定与角色按各自种子键清理。
	var menuFloor, roleMenuFloor, deptFloor, roleDeptFloor uint
	db.Raw("SELECT COALESCE(MAX(id), 0) FROM menus").Scan(&menuFloor)
	db.Raw("SELECT COALESCE(MAX(id), 0) FROM role_menus").Scan(&roleMenuFloor)
	db.Raw("SELECT COALESCE(MAX(id), 0) FROM departments").Scan(&deptFloor)
	db.Raw("SELECT COALESCE(MAX(id), 0) FROM role_departments").Scan(&roleDeptFloor)
	cleanup := func() {
		db.Exec("DELETE FROM role_menus WHERE id > ?", roleMenuFloor)
		db.Exec("DELETE FROM menus WHERE id > ?", menuFloor)
		db.Exec("DELETE FROM user_departments WHERE user_id IN (801, 802)")
		db.Exec("DELETE FROM role_departments WHERE id > ?", roleDeptFloor)
		db.Exec("DELETE FROM departments WHERE id > ?", deptFloor)
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id = 801")
		db.Exec("DELETE FROM roles WHERE title = 'md-role-a'")
	}
	cleanup()
	t.Cleanup(cleanup)

	roleA := &model.Role{Title: "md-role-a", State: 1}
	require.NoError(t, NewRole().Create(ctx, roleA))
	require.NoError(t, NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{{UserID: 801, RoleID: roleA.ID}}))

	m1 := &model.Menu{ParentID: 0, Title: "系统", Type: attr.MenuTypeDirectory, Sort: 1, State: 1}
	m2 := &model.Menu{ParentID: 0, Title: "页面A", Type: attr.MenuTypePage, Path: "/a", Sort: 2, State: 1}
	m3 := &model.Menu{ParentID: 0, Title: "页面B", Type: attr.MenuTypePage, Path: "/b", Sort: 3, State: 1}
	m4 := &model.Menu{ParentID: 0, Title: "停用页", Type: attr.MenuTypePage, Path: "/off", Sort: 4, State: 0}
	require.NoError(t, NewMenu().Create(ctx, m1))
	require.NoError(t, NewMenu().Create(ctx, m2))
	require.NoError(t, NewMenu().Create(ctx, m3))
	require.NoError(t, NewMenu().Create(ctx, m4))
	require.NoError(t, NewRoleMenu().Creates(ctx, []*model.RoleMenu{
		{RoleID: roleA.ID, MenuID: m1.ID},
		{RoleID: roleA.ID, MenuID: m2.ID},
		{RoleID: roleA.ID, MenuID: m4.ID}, // 停用菜单：授权但不可见（启用过滤）
	}))

	d1 := &model.Department{ParentID: 0, Title: "总部", Sort: 1, State: 1}
	require.NoError(t, NewDepartment().Create(ctx, d1))
	d11 := &model.Department{ParentID: d1.ID, Title: "研发", Sort: 1, State: 1}
	require.NoError(t, NewDepartment().Create(ctx, d11))
	d111 := &model.Department{ParentID: d11.ID, Title: "后端组", Sort: 1, State: 1}
	require.NoError(t, NewDepartment().Create(ctx, d111))
	d12 := &model.Department{ParentID: d1.ID, Title: "市场", Sort: 2, State: 1}
	require.NoError(t, NewDepartment().Create(ctx, d12))
	require.NoError(t, NewUserDepartment().Creates(ctx, []*model.UserDepartment{
		{UserID: 802, DepartmentID: d11.ID, IsPrimary: true},
		{UserID: 802, DepartmentID: d12.ID},
	}))
	return roleA.ID
}

// TestMenusOfUser 菜单按角色过滤：角色 A 只见 A 的
// 启用菜单；停用菜单不参与；无绑定用户空集。
func TestMenusOfUser(t *testing.T) {
	seedMenuDept(t)
	ctx := context.Background()

	menus, err := NewMenu().MenusOfUser(ctx, 801)
	require.NoError(t, err)
	titles := map[string]bool{}
	for _, m := range menus {
		titles[m.Title] = true
	}
	assert.True(t, titles["系统"] && titles["页面A"], "角色 A 的授权菜单可见")
	assert.False(t, titles["页面B"], "未授权角色 B 菜单不可见（越权防护）")
	assert.False(t, titles["停用页"], "停用菜单不参与")

	menus, err = NewMenu().MenusOfUser(ctx, 999)
	require.NoError(t, err)
	assert.Empty(t, menus, "无绑定用户空集")
}

// TestMenusOfUserDedupsAcrossRoles 同一菜单经两个角色到达时在查询源头去重：
// 用户持角色 A、B，两角色都绑定「系统」目录——MenusOfUser 只返回一行（DISTINCT
// 作用于菜单全列，方言无关；用户菜单树的 join 重复行不再只靠上层树构建的首行
// 去重兜底）。SQL 形态经临时捕获 gorm 日志钉住（用例结束还原 logger）。
func TestMenusOfUserDedupsAcrossRoles(t *testing.T) {
	seedMenuDept(t)
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())

	// 角色 B 同样绑定「系统」（其 role_menus 行落在种子的 id 段清理范围内）；
	// 用户 801 再持角色 B → 「系统」经两角色到达
	roleB := &model.Role{Title: "md-role-b", State: 1}
	require.NoError(t, NewRole().Create(ctx, roleB))
	t.Cleanup(func() { db.Exec("DELETE FROM roles WHERE title = ?", roleB.Title) })
	var system model.Menu
	require.NoError(t, db.Where("title = ?", "系统").First(&system).Error)
	require.NoError(t, NewRoleMenu().Creates(ctx, []*model.RoleMenu{{RoleID: roleB.ID, MenuID: system.ID}}))
	require.NoError(t, NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{{UserID: 801, RoleID: roleB.ID}}))

	// 捕获实际执行的 SQL（Info 级打印每条语句）
	var sqlLog bytes.Buffer
	prevLogger := db.Logger
	db.Logger = logger.New(log.New(&sqlLog, "", 0), logger.Config{LogLevel: logger.Info})
	t.Cleanup(func() { db.Logger = prevLogger })

	menus, err := NewMenu().MenusOfUser(ctx, 801)
	require.NoError(t, err)
	require.Len(t, menus, 2, "经两角色到达的「系统」只返回一次 + 页面A")
	for _, m := range menus {
		assert.Contains(t, []string{"系统", "页面A"}, m.Title, "去重不丢菜单、不混入未授权/停用菜单")
	}
	assert.Regexp(t, `SELECT DISTINCT`, sqlLog.String(), "去重须落在查询源头（SELECT DISTINCT）")
}

// TestUserDepartment 用户部门绑定 join 与主部门。
func TestUserDepartment(t *testing.T) {
	seedMenuDept(t)
	ctx := context.Background()

	uds, err := NewUserDepartment().DepartmentsOfUser(ctx, 802)
	require.NoError(t, err)
	assert.Len(t, uds, 2, "用户 802 绑定研发+市场")

	primary, err := NewUserDepartment().PrimaryDepartmentOfUser(ctx, 802)
	require.NoError(t, err)
	require.NotNil(t, primary)
	assert.Equal(t, "研发", primary.Title, "主部门=研发")

	// 无绑定用户：nil 非错误
	primary, err = NewUserDepartment().PrimaryDepartmentOfUser(ctx, 999)
	require.NoError(t, err)
	assert.Nil(t, primary)
}
