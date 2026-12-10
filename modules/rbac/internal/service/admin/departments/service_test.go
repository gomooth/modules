package departments

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"

	"github.com/gomooth/xerror"

	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// seedDepts 部门域种子：d1(根)>d11(研发)>d111 + d12(市场)；用户 851 绑
// d11（主）；角色 scope-custom（DataScopeCustom 集={d12}）绑用户 852；
// super 绑用户 1。
func seedDepts(t *testing.T) (d1, d11, d111, d12 uint) {
	t.Helper()
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(
		&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{},
		&model.Menu{}, &model.RoleMenu{}, &model.Department{}, &model.UserDepartment{}, &model.RoleDepartment{},
	))
	cleanup := func() {
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id IN (851, 852, 853)")
		db.Exec("DELETE FROM user_departments WHERE user_id IN (851, 852)")
		db.Exec("DELETE FROM role_departments WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'dept-svc-%')")
		db.Exec("DELETE FROM departments WHERE title LIKE 'dept-svc-%'")
		db.Exec("DELETE FROM roles WHERE title LIKE 'dept-svc-%'")
	}
	cleanup()
	t.Cleanup(cleanup)

	mk := func(parentID uint, title string) *model.Department {
		d := &model.Department{ParentID: parentID, Title: title, Sort: 1, State: 1}
		require.NoError(t, dao.NewDepartment().Create(ctx, d))
		return d
	}
	md1 := mk(0, "dept-svc-总部")
	md11 := mk(md1.ID, "dept-svc-研发")
	md111 := mk(md11.ID, "dept-svc-后端")
	md12 := mk(md1.ID, "dept-svc-市场")

	require.NoError(t, dao.NewUserDepartment().Creates(ctx, []*model.UserDepartment{
		{UserID: 851, DepartmentID: md11.ID, IsPrimary: true},
	}))

	custom := &model.Role{Title: "dept-svc-custom", State: 1, DataScope: attr.DataScopeCustom}
	require.NoError(t, dao.NewRole().Create(ctx, custom))
	require.NoError(t, dao.NewRoleDepartment().Creates(ctx, []*model.RoleDepartment{{RoleID: custom.ID, DepartmentID: md12.ID}}))
	require.NoError(t, dao.NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{{UserID: 852, RoleID: custom.ID}}))

	return md1.ID, md11.ID, md111.ID, md12.ID
}

// ensureSuper 测试进程无 BootHook——super 按需自建并绑用户 1。
func ensureSuper(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	super, err := dao.NewRole().FirstByTitle(ctx, "super")
	if err != nil {
		super = &model.Role{Title: "super", State: 1, DataScope: attr.DataScopeAll}
		require.NoError(t, dao.NewRole().Create(ctx, super))
	}
	_, berr := dao.NewRbacUserRole().BindFirstOrCreate(ctx, 853, super.ID)
	require.NoError(t, berr)
}

// TestDeptCRUD 部门树 CRUD：树形列表/创建/修改/删除（无子部门才可删）。
func TestDeptCRUD(t *testing.T) {
	d1, _, _, _ := seedDepts(t)
	ctx := context.Background()
	svc := new(Service)

	// super 全树
	ensureSuper(t)
	tree, err := svc.Tree(ctx, 853)
	require.NoError(t, err)
	require.Len(t, tree, 1, "根=总部")
	require.Len(t, tree[0].Children, 2)

	// 创建子部门
	created, err := svc.Create(ctx, &CreateRequest{ParentID: d1, Title: "dept-svc-新组", Sort: 3, State: 1})
	require.NoError(t, err)
	assert.NotZero(t, created.ID)

	// 修改
	modified, err := svc.Modify(ctx, created.ID, &ModifyRequest{CreateRequest{ParentID: d1, Title: "dept-svc-改名", Sort: 3, State: 1}})
	require.NoError(t, err)
	assert.Equal(t, "dept-svc-改名", modified.Title)

	// 删除（叶子可删）
	require.NoError(t, svc.Delete(ctx, created.ID))
	// 有子部门不可删
	require.Error(t, svc.Delete(ctx, d1), "有子部门的删除应被拒绝")
}

// TestUserDepartmentsReplace 用户-部门绑定全量替换（含主部门标记）。
func TestUserDepartmentsReplace(t *testing.T) {
	_, d11, _, d12 := seedDepts(t)
	ctx := context.Background()
	svc := new(Service)

	require.NoError(t, svc.ReplaceUserDepartments(ctx, 851, []UserDepartmentItem{
		{DepartmentID: d11, IsPrimary: true},
		{DepartmentID: d12, IsPrimary: false},
	}))
	depts, err := dao.NewUserDepartment().DepartmentsOfUser(ctx, 851)
	require.NoError(t, err)
	assert.Len(t, depts, 2)

	primary, err := dao.NewUserDepartment().PrimaryDepartmentOfUser(ctx, 851)
	require.NoError(t, err)
	require.NotNil(t, primary)
	assert.Equal(t, "dept-svc-研发", primary.Title)

	// 替换为单一主部门
	require.NoError(t, svc.ReplaceUserDepartments(ctx, 851, []UserDepartmentItem{{DepartmentID: d12, IsPrimary: true}}))
	depts, err = dao.NewUserDepartment().DepartmentsOfUser(ctx, 851)
	require.NoError(t, err)
	assert.Len(t, depts, 1)
	primary, err = dao.NewUserDepartment().PrimaryDepartmentOfUser(ctx, 851)
	require.NoError(t, err)
	require.NotNil(t, primary)
	assert.Equal(t, "dept-svc-市场", primary.Title)

	// 不存在的部门拒绝
	require.Error(t, svc.ReplaceUserDepartments(ctx, 851, []UserDepartmentItem{{DepartmentID: 99999}}))
}

// TestRoleScopeSet 角色数据权限设置（data_scope+自定义集替换）。
func TestRoleScopeSet(t *testing.T) {
	_, _, _, d12 := seedDepts(t)
	ctx := context.Background()
	svc := new(Service)

	role, err := dao.NewRole().FirstByTitle(ctx, "dept-svc-custom")
	require.NoError(t, err)

	// 改为「本部门」
	require.NoError(t, svc.SetRoleScope(ctx, role.ID, &RoleScopeRequest{DataScope: uint8(attr.DataScopeSelfDept)}))
	got, err := dao.NewRole().First(ctx, role.ID)
	require.NoError(t, err)
	assert.Equal(t, attr.DataScopeSelfDept, got.DataScope)

	// 改回自定义（集={d12}）
	require.NoError(t, svc.SetRoleScope(ctx, role.ID, &RoleScopeRequest{DataScope: uint8(attr.DataScopeCustom), DepartmentIDs: []uint{d12}}))
	ids, err := dao.NewRoleDepartment().DepartmentIDsOfRole(ctx, role.ID)
	require.NoError(t, err)
	assert.ElementsMatch(t, []uint{d12}, ids)

	// scope 立即生效（852 的新 scope 解析）
	sc, err := core.ScopeOf(ctx, 852)
	require.NoError(t, err)
	assert.Equal(t, attr.DataScopeCustom, sc.Strategy)
	assert.Equal(t, []uint{d12}, sc.DeptIDs)

	// 自定义但空集：scope 解析空集（不回退）
	require.NoError(t, svc.SetRoleScope(ctx, role.ID, &RoleScopeRequest{DataScope: uint8(attr.DataScopeCustom)}))
	sc, err = core.ScopeOf(ctx, 852)
	require.NoError(t, err)
	assert.Empty(t, sc.DeptIDs, "自定义空集=空可见（不回退）")
}

// TestTreeScopeFiltered 部门树 scope 自举（范本核心）：
// super/全部=全树；自定义={d12}→市场+祖先链（总部）；空集=空树。
func TestTreeScopeFiltered(t *testing.T) {
	_, _, _, _ = seedDepts(t)
	ctx := context.Background()
	svc := new(Service)

	// super 全树
	ensureSuper(t)
	tree, err := svc.Tree(ctx, 853)
	require.NoError(t, err)
	require.Len(t, tree, 1)

	// 852（自定义={d12}）：树=总部>市场（祖先链补齐）——研发/后端不可见
	tree, err = svc.Tree(ctx, 852)
	require.NoError(t, err)
	require.Len(t, tree, 1, "根=总部（祖先链）")
	require.Len(t, tree[0].Children, 1)
	assert.Equal(t, "dept-svc-市场", tree[0].Children[0].Title)

	// 851（无角色）：空树（空集不回退）
	tree, err = svc.Tree(ctx, 851)
	require.NoError(t, err)
	assert.Empty(t, tree, "无角色用户=空树（fail-secure）")
}

// TestReplaceUserDepartmentsValidateMultiPrimary 绑定请求校验：主部门至多一条（零条放行）。
func TestReplaceUserDepartmentsValidateMultiPrimary(t *testing.T) {
	in := &ReplaceUserDepartmentsRequest{Departments: []UserDepartmentItem{
		{DepartmentID: 1, IsPrimary: true},
		{DepartmentID: 2, IsPrimary: true},
	}}
	err := in.Validate()
	assert.Error(t, err, "两条主部门应拒绝")
	assert.True(t, xerror.IsErrorCode(err, ecode.DeptPrimaryInvalid.Code()), "应返回主部门绑定非法业务码，got %v", err)

	// 零条主部门放行（现状语义保持）
	ok := &ReplaceUserDepartmentsRequest{Departments: []UserDepartmentItem{
		{DepartmentID: 1}, {DepartmentID: 2, IsPrimary: true},
	}}
	assert.NoError(t, ok.Validate())
	// 单条主部门放行
	ok1 := &ReplaceUserDepartmentsRequest{Departments: []UserDepartmentItem{{DepartmentID: 3, IsPrimary: true}}}
	assert.NoError(t, ok1.Validate())
}

// TestDeleteDeptWithDisabledChild 删除防御：仅存停用子部门同样拒绝（原实现只查启用部门，停用子部门漏判）。
func TestDeleteDeptWithDisabledChild(t *testing.T) {
	_, _, _, _ = seedDepts(t)
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())

	parent := &model.Department{ParentID: 0, Title: "dept-svc-停用子父", Sort: 1, State: 1}
	require.NoError(t, dao.NewDepartment().Create(ctx, parent))
	child := &model.Department{ParentID: parent.ID, Title: "dept-svc-停用子", Sort: 1, State: 0}
	require.NoError(t, dao.NewDepartment().Create(ctx, child))
	t.Cleanup(func() {
		db.Exec("DELETE FROM departments WHERE title LIKE 'dept-svc-停用子%'")
	})

	err := new(Service).Delete(ctx, parent.ID)
	assert.Error(t, err, "存在停用子部门也应拒绝删除")
	assert.True(t, xerror.IsErrorCode(err, ecode.DeptHasChildren.Code()), "错误码保持部门存在子部门，got %v", err)

	// 清理防御通过后行仍在
	got, err := dao.NewDepartment().First(ctx, parent.ID)
	require.NoError(t, err)
	assert.NotNil(t, got)
}
