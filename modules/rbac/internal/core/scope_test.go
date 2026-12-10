package core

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

// seedScope scope 种子：用户 901=super；902 持「本部门」角色（绑部门 d2）；
// 903 持「及下级」角色（绑 d2）；904 持「自定义」角色（集={d3}）；905 持
// 「全部」角色；906 持「本部门」角色但**无部门绑定**（空集语义）。
func seedScope(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(
		&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{},
		&model.Menu{}, &model.RoleMenu{}, &model.Department{}, &model.UserDepartment{}, &model.RoleDepartment{},
	))
	cleanup := func() {
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id BETWEEN 900 AND 999")
		db.Exec("DELETE FROM user_departments WHERE user_id BETWEEN 900 AND 999")
		db.Exec("DELETE FROM role_departments WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'scope-%')")
		db.Exec("DELETE FROM roles WHERE title LIKE 'scope-%'")
		// super 是跨测试共享保留角色：仅当无任何绑定残留时才删——并行包
		// 测试各自只清自己的绑定，最后清空绑定的一方顺带完成角色清理
		// （无条件互删会竞态删掉对方断言依赖的行）。
		db.Exec("DELETE FROM roles WHERE title = 'super' AND NOT EXISTS (SELECT 1 FROM rbac_user_roles WHERE role_id = roles.id)")
		db.Exec("DELETE FROM departments WHERE title LIKE 'scope-%'")
	}
	cleanup()
	t.Cleanup(cleanup)

	// super
	super, err := dao.NewRole().FirstByTitle(ctx, "super")
	if err != nil {
		super = &model.Role{Title: "super", State: 1, DataScope: attr.DataScopeAll}
		require.NoError(t, dao.NewRole().Create(ctx, super))
	}
	_, berr := dao.NewRbacUserRole().BindFirstOrCreate(ctx, 901, super.ID)
	require.NoError(t, berr)
	t.Cleanup(func() { db.Exec("DELETE FROM rbac_user_roles WHERE user_id = 901") })

	// 部门树：d1(根) > d2 > d21 + d3
	d1 := &model.Department{Title: "scope-总部", State: 1}
	d2 := &model.Department{Title: "scope-研发", State: 1}
	d3 := &model.Department{Title: "scope-市场", State: 1}
	require.NoError(t, dao.NewDepartment().Create(ctx, d1))
	d2.ParentID = d1.ID
	require.NoError(t, dao.NewDepartment().Create(ctx, d2))
	d3.ParentID = d1.ID
	require.NoError(t, dao.NewDepartment().Create(ctx, d3))
	d21 := &model.Department{Title: "scope-后端", State: 1, ParentID: d2.ID}
	require.NoError(t, dao.NewDepartment().Create(ctx, d21))

	bindUser := func(userID uint, title string, scope attr.DataScope) *model.Role {
		r := &model.Role{Title: title, State: 1, DataScope: scope}
		require.NoError(t, dao.NewRole().Create(ctx, r))
		require.NoError(t, dao.NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{{UserID: userID, RoleID: r.ID}}))
		return r
	}

	bindUser(902, "scope-本部门", attr.DataScopeSelfDept)
	require.NoError(t, dao.NewUserDepartment().Creates(ctx, []*model.UserDepartment{{UserID: 902, DepartmentID: d2.ID, IsPrimary: true}}))

	bindUser(903, "scope-及下级", attr.DataScopeSelfDeptAndChildren)
	require.NoError(t, dao.NewUserDepartment().Creates(ctx, []*model.UserDepartment{{UserID: 903, DepartmentID: d2.ID, IsPrimary: true}}))

	custom := bindUser(904, "scope-自定义", attr.DataScopeCustom)
	require.NoError(t, dao.NewRoleDepartment().Creates(ctx, []*model.RoleDepartment{{RoleID: custom.ID, DepartmentID: d3.ID}}))

	bindUser(905, "scope-全部", attr.DataScopeAll)

	bindUser(906, "scope-空集", attr.DataScopeSelfDept) // 无部门绑定
}

// TestScopeOf 策略解析全形态。
func TestScopeOf(t *testing.T) {
	seedScope(t)
	ctx := context.Background()

	// super：无限制
	sc, err := ScopeOf(ctx, 901)
	require.NoError(t, err)
	assert.True(t, sc.IsSuper)
	assert.Equal(t, attr.DataScopeAll, sc.Strategy)

	// 全部
	sc, err = ScopeOf(ctx, 905)
	require.NoError(t, err)
	assert.False(t, sc.IsSuper)
	assert.Equal(t, attr.DataScopeAll, sc.Strategy)
	assert.Empty(t, sc.DeptIDs, "全部策略部门集为空（消费方视作无限制）")

	// 本部门：=绑定部门（d2）
	sc, err = ScopeOf(ctx, 902)
	require.NoError(t, err)
	assert.Equal(t, attr.DataScopeSelfDept, sc.Strategy)
	assert.Equal(t, []uint{deptID(t, "scope-研发")}, sc.DeptIDs)

	// 及下级：绑定+子孙（d2+d21）
	sc, err = ScopeOf(ctx, 903)
	require.NoError(t, err)
	assert.Equal(t, attr.DataScopeSelfDeptAndChildren, sc.Strategy)
	assert.ElementsMatch(t, []uint{deptID(t, "scope-研发"), deptID(t, "scope-后端")}, sc.DeptIDs)

	// 自定义：集合并集（d3）
	sc, err = ScopeOf(ctx, 904)
	require.NoError(t, err)
	assert.Equal(t, attr.DataScopeCustom, sc.Strategy)
	assert.Equal(t, []uint{deptID(t, "scope-市场")}, sc.DeptIDs)

	// 本部门但无绑定：空集（不回退全量——钉死）
	sc, err = ScopeOf(ctx, 906)
	require.NoError(t, err)
	assert.Equal(t, attr.DataScopeSelfDept, sc.Strategy)
	assert.Empty(t, sc.DeptIDs, "无部门绑定的本部门策略=空集（不回退全量）")

	// 无角色用户：空集
	sc, err = ScopeOf(ctx, 999)
	require.NoError(t, err)
	assert.Empty(t, sc.DeptIDs)
}

func deptID(t *testing.T, title string) uint {
	t.Helper()
	ctx := context.Background()
	depts, err := dao.NewDepartment().All(ctx)
	require.NoError(t, err)
	for _, d := range depts {
		if d.Title == title {
			return d.ID
		}
	}
	t.Fatalf("部门 %s 不存在", title)
	return 0
}

// TestScopeOfMultiRole 多角色混合：各角色按各自策略解析部门集后取并集。
func TestScopeOfMultiRole(t *testing.T) {
	seedScope(t)
	ctx := context.Background()

	bindRole := func(userID uint, title string, scope attr.DataScope) *model.Role {
		r := &model.Role{Title: title, State: 1, DataScope: scope}
		require.NoError(t, dao.NewRole().Create(ctx, r))
		require.NoError(t, dao.NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{{UserID: userID, RoleID: r.ID}}))
		return r
	}

	d2 := deptID(t, "scope-研发")
	d21 := deptID(t, "scope-后端")
	d3 := deptID(t, "scope-市场")

	// 「及下级（绑 d2）」+「自定义 {d3}」→ d2+d21+d3
	bindRole(910, "scope-混合-及下级", attr.DataScopeSelfDeptAndChildren)
	require.NoError(t, dao.NewUserDepartment().Creates(ctx, []*model.UserDepartment{{UserID: 910, DepartmentID: d2, IsPrimary: true}}))
	rc := bindRole(910, "scope-混合-自定义", attr.DataScopeCustom)
	require.NoError(t, dao.NewRoleDepartment().Creates(ctx, []*model.RoleDepartment{{RoleID: rc.ID, DepartmentID: d3}}))

	sc, err := ScopeOf(ctx, 910)
	require.NoError(t, err)
	assert.Equal(t, attr.DataScopeCustom, sc.Strategy)
	assert.ElementsMatch(t, []uint{d2, d21, d3}, sc.DeptIDs)

	// 「本部门（绑 d2）」+「自定义 {d3}」→ d2+d3
	bindRole(911, "scope-混合-本部门", attr.DataScopeSelfDept)
	require.NoError(t, dao.NewUserDepartment().Creates(ctx, []*model.UserDepartment{{UserID: 911, DepartmentID: d2, IsPrimary: true}}))
	rc2 := bindRole(911, "scope-混合-自定义2", attr.DataScopeCustom)
	require.NoError(t, dao.NewRoleDepartment().Creates(ctx, []*model.RoleDepartment{{RoleID: rc2.ID, DepartmentID: d3}}))

	sc, err = ScopeOf(ctx, 911)
	require.NoError(t, err)
	assert.ElementsMatch(t, []uint{d2, d3}, sc.DeptIDs)

	// 「自定义空集」+「及下级（绑 d2）」→ 不收窄（=只有及下级）
	bindRole(912, "scope-混合-空自定义", attr.DataScopeCustom)
	bindRole(912, "scope-混合-及下级2", attr.DataScopeSelfDeptAndChildren)
	require.NoError(t, dao.NewUserDepartment().Creates(ctx, []*model.UserDepartment{{UserID: 912, DepartmentID: d2, IsPrimary: true}}))

	sc, err = ScopeOf(ctx, 912)
	require.NoError(t, err)
	// Strategy 恒为最宽角色策略（自定义>及下级），空集不收窄部门集
	assert.Equal(t, attr.DataScopeCustom, sc.Strategy)
	assert.ElementsMatch(t, []uint{d2, d21}, sc.DeptIDs)

	// 任一角色为「全部」→ 无限制
	bindRole(913, "scope-混合-本部门2", attr.DataScopeSelfDept)
	bindRole(913, "scope-混合-全部", attr.DataScopeAll)

	sc, err = ScopeOf(ctx, 913)
	require.NoError(t, err)
	assert.False(t, sc.IsSuper)
	assert.Equal(t, attr.DataScopeAll, sc.Strategy)
	assert.True(t, sc.Unrestricted())
	assert.Empty(t, sc.DeptIDs)
}
