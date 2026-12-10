package menus

import (
	"context"
	"testing"

	"github.com/gomooth/xerror"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
	"server-api/modules/rbac/internal/service/admin/departments"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// cacheBehaviorGate 缓存行为用例需 Cache 组件（sqlite 开箱形态 disabled 时
// 菜单树缓存降级直查——缓存命中期断言无从成立，该形态 skip；降级路径的行
// 为验证归无缓存组件形态的直查行为覆盖）。与 core 包 cachePermCheckGate
// 同款（同包测试函数不可跨包引用，本包自持）。
func cacheBehaviorGate(t *testing.T) {
	t.Helper()
	if !config.Current().Data.Cache.Enabled {
		t.Skip("cache 未启用（sqlite 开箱形态）——缓存行为用例需 Cache 组件")
	}
}

// seedMenus 菜单域种子：目录m1>页面m11 + 独立根页面m12；角色 A 授 m1+m11；
// 用户 801 持 A。
func seedMenus(t *testing.T) (m1, m11, m12, roleAID uint) {
	t.Helper()
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(
		&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{},
		&model.Menu{}, &model.RoleMenu{}, &model.Department{}, &model.UserDepartment{}, &model.RoleDepartment{},
	))
	// 收窄清理：按本用例起步后的 id 段清理（覆盖种子与用例体内新建的行），
	// 不触碰其他用例的菜单数据；绑定与角色按各自种子键清理。
	var menuFloor, roleMenuFloor uint
	db.Raw("SELECT COALESCE(MAX(id), 0) FROM menus").Scan(&menuFloor)
	db.Raw("SELECT COALESCE(MAX(id), 0) FROM role_menus").Scan(&roleMenuFloor)
	cleanup := func() {
		db.Exec("DELETE FROM role_menus WHERE id > ?", roleMenuFloor)
		db.Exec("DELETE FROM menus WHERE id > ?", menuFloor)
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id = 801")
		db.Exec("DELETE FROM roles WHERE title = 'svc-menus-a'")
		// 菜单树缓存键按版本号派生：删表不失效缓存，跨轮/跨进程会命中
		// 旧树 JSON——清库同时 bump 版本（生产写路径同款失效语义）。
		_ = core.InvalidatePermSet(context.Background())
	}
	cleanup()
	t.Cleanup(cleanup)

	roleA := &model.Role{Title: "svc-menus-a", State: 1}
	require.NoError(t, dao.NewRole().Create(ctx, roleA))
	require.NoError(t, dao.NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{{UserID: 801, RoleID: roleA.ID}}))

	mm1 := &model.Menu{Title: "目录一", Type: attr.MenuTypeDirectory, Sort: 1, State: 1}
	require.NoError(t, dao.NewMenu().Create(ctx, mm1))
	mm11 := &model.Menu{Title: "页面A", Type: attr.MenuTypePage, Path: "/a", Sort: 1, State: 1, ParentID: mm1.ID}
	require.NoError(t, dao.NewMenu().Create(ctx, mm11))
	mm12 := &model.Menu{Title: "页面B", Type: attr.MenuTypePage, Path: "/b", Sort: 2, State: 1}
	require.NoError(t, dao.NewMenu().Create(ctx, mm12))
	require.NoError(t, dao.NewRoleMenu().Creates(ctx, []*model.RoleMenu{
		{RoleID: roleA.ID, MenuID: mm1.ID},
		{RoleID: roleA.ID, MenuID: mm11.ID},
	}))
	return mm1.ID, mm11.ID, mm12.ID, roleA.ID
}

// TestMenuTreeCRUD 菜单树 CRUD 与全树响应。
func TestMenuTreeCRUD(t *testing.T) {
	seedMenus(t)
	ctx := context.Background()
	svc := new(Service)

	tree, err := svc.Tree(ctx)
	require.NoError(t, err)
	require.Len(t, tree, 2, "目录一+页面B 两根")
	found := false
	for _, n := range tree {
		if n.Title == "目录一" {
			found = true
			require.Len(t, n.Children, 1)
			assert.Equal(t, "页面A", n.Children[0].Title)
		}
	}
	assert.True(t, found)

	created, err := svc.Create(ctx, &CreateRequest{ParentID: 0, Title: "新目录", Type: 1, Sort: 5, State: 1})
	require.NoError(t, err)
	assert.NotZero(t, created.ID)

	modified, err := svc.Modify(ctx, created.ID, &ModifyRequest{CreateRequest{ParentID: 0, Title: "改名", Type: 1, Sort: 5, State: 1}})
	require.NoError(t, err)
	assert.Equal(t, "改名", modified.Title)

	require.NoError(t, svc.Delete(ctx, created.ID))
}

// TestRoleMenusReplace 角色-菜单全量替换（差集+复活+拒绝零变更）。
func TestRoleMenusReplace(t *testing.T) {
	m1, m11, m12, roleA := seedMenus(t)
	ctx := context.Background()
	svc := new(Service)

	require.NoError(t, svc.ReplaceRoleMenus(ctx, roleA, []uint{m12}))
	ids, err := dao.NewRoleMenu().MenuIDsOfRole(ctx, roleA)
	require.NoError(t, err)
	assert.ElementsMatch(t, []uint{m12}, ids)

	require.NoError(t, svc.ReplaceRoleMenus(ctx, roleA, []uint{m1, m11}))
	ids, err = dao.NewRoleMenu().MenuIDsOfRole(ctx, roleA)
	require.NoError(t, err)
	assert.ElementsMatch(t, []uint{m1, m11}, ids, "差集三段式复活语义")

	require.Error(t, svc.ReplaceRoleMenus(ctx, roleA, []uint{99999}))
	ids, err = dao.NewRoleMenu().MenuIDsOfRole(ctx, roleA)
	require.NoError(t, err)
	assert.ElementsMatch(t, []uint{m1, m11}, ids, "拒绝时零变更")
}

// TestMenusOfUser 用户菜单树过滤。
func TestMenusOfUser(t *testing.T) {
	seedMenus(t)
	ctx := context.Background()

	menus, err := new(Service).MenusOfUser(ctx, 801)
	require.NoError(t, err)
	titles := map[string]bool{}
	var walk func(nodes []MenuNode)
	walk = func(nodes []MenuNode) {
		for _, n := range nodes {
			titles[n.Title] = true
			walk(n.Children)
		}
	}
	walk(menus)
	assert.True(t, titles["目录一"] && titles["页面A"], "授权菜单可见")
	assert.False(t, titles["页面B"], "未授权菜单不可见（越权防护）")

	// super 全量（自建 super+绑定用户 1——测试进程不跑 BootHook）
	db, _ := global.Database().Get(dao.DBName())
	super, err := dao.NewRole().FirstByTitle(ctx, "super")
	if err != nil {
		super = &model.Role{Title: "super", State: 1, DataScope: attr.DataScopeAll}
		require.NoError(t, dao.NewRole().Create(ctx, super))
	}
	_, berr := dao.NewRbacUserRole().BindFirstOrCreate(ctx, 802, super.ID)
	require.NoError(t, berr)
	t.Cleanup(func() { db.Exec("DELETE FROM rbac_user_roles WHERE user_id = 802 AND role_id = ?", super.ID) })

	menus, err = new(Service).MenusOfUser(ctx, 802)
	require.NoError(t, err)
	assert.True(t, len(menus) >= 2, "super 全量启用菜单（含未分配）")
}

// TestCreateMenuVisibleCreateInvalidatesCache 新建菜单后管理面菜单树立即可见
// （Create 成功后失效全树缓存——缓存期新建读旧值属历史缺陷行为）。
func TestCreateMenuVisibleCreateInvalidatesCache(t *testing.T) {
	cacheBehaviorGate(t)
	seedMenus(t)
	ctx := context.Background()
	svc := new(Service)

	// 预热：缓存期建立
	tree, err := svc.Tree(ctx)
	require.NoError(t, err)
	require.Len(t, tree, 2)

	created, err := svc.Create(ctx, &CreateRequest{ParentID: 0, Title: "新建立即可见", Type: 1, Sort: 9, State: 1})
	require.NoError(t, err)
	require.NotZero(t, created.ID)

	// 新建后立即读树：须含新菜单（失效调用缺失时缓存命中期读旧值）
	tree, err = svc.Tree(ctx)
	require.NoError(t, err)
	found := false
	var walk func(nodes []MenuNode)
	walk = func(nodes []MenuNode) {
		for _, n := range nodes {
			if n.Title == "新建立即可见" {
				found = true
			}
			walk(n.Children)
		}
	}
	walk(tree)
	assert.True(t, found, "新建菜单应立即出现在菜单树中")

	// departments.Create 同步补失效调用（部门行无缓存读者，行为无树断言）
	deptSvc := new(departments.Service)
	dcreated, err := deptSvc.Create(ctx, &departments.CreateRequest{ParentID: 0, Title: "部门-缓存失效同款", Sort: 1, State: 1})
	require.NoError(t, err)
	assert.NotZero(t, dcreated.ID)
}

// TestMenusCacheAndInvalidate 菜单缓存行为（版本号失效：库变更绕过 dao
// 直改→缓存期读旧值→失效后读新值）。
func TestMenusCacheAndInvalidate(t *testing.T) {
	cacheBehaviorGate(t)
	seedMenus(t)
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())

	tree, err := new(Service).Tree(ctx)
	require.NoError(t, err)
	require.Len(t, tree, 2)

	// 绕过 dao 停用「页面B」
	require.NoError(t, db.Exec("UPDATE menus SET state = 0 WHERE title = '页面B'").Error)

	// 缓存期：读旧值
	tree, err = new(Service).Tree(ctx)
	require.NoError(t, err)
	assert.Len(t, tree, 2, "缓存命中期返回旧树")

	// 失效后：直查新值
	require.NoError(t, core.InvalidatePermSet(ctx))
	tree, err = new(Service).Tree(ctx)
	require.NoError(t, err)
	assert.Len(t, tree, 1, "失效后新树（停用菜单退出）")
}

// TestCreateRequestValidateType 菜单类型值域校验：1-3 合法，非法值拒绝并返回业务码。
func TestCreateRequestValidateType(t *testing.T) {
	for _, legal := range []uint8{1, 2, 3} {
		in := &CreateRequest{Title: "合法菜单", Type: legal, State: 1}
		assert.NoError(t, in.Validate(), "type=%d 应放行", legal)
	}

	in := &CreateRequest{Title: "合法菜单", Type: 99, State: 1}
	err := in.Validate()
	assert.Error(t, err, "非法菜单类型应拒绝")
	assert.True(t, xerror.IsErrorCode(err, ecode.MenuTypeInvalid.Code()), "应返回菜单类型非法业务码，got %v", err)
}
