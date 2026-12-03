package menus

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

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
	cleanup := func() {
		db.Exec("DELETE FROM role_menus")
		db.Exec("DELETE FROM menus")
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
	require.NoError(t, dao.NewRbacUserRole().BindFirstOrCreate(ctx, 802, super.ID))
	t.Cleanup(func() { db.Exec("DELETE FROM rbac_user_roles WHERE user_id = 802 AND role_id = ?", super.ID) })

	menus, err = new(Service).MenusOfUser(ctx, 802)
	require.NoError(t, err)
	assert.True(t, len(menus) >= 2, "super 全量启用菜单（含未分配）")
}

// TestMenusCacheAndInvalidate 菜单缓存行为（版本号失效：库变更绕过 dao
// 直改→缓存期读旧值→失效后读新值）。
func TestMenusCacheAndInvalidate(t *testing.T) {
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
