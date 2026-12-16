package menus

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/eko/gocache/lib/v4/cache"
	"github.com/eko/gocache/lib/v4/store"
	redisstore "github.com/eko/gocache/store/redis/v4"
	"github.com/gomooth/xerror"
	"github.com/redis/go-redis/v9"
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

// newStringCacheOverride 注入 miniredis 字符串缓存覆盖（用例结束自复位），
// 返回覆盖存储供键落点断言：覆盖非 nil 时缓存路径取覆盖实例——config cache
// 未启用形态（sqlite 开箱）下缓存行为用例同样可跑，不再依赖平台 Cache 组件开关。
func newStringCacheOverride(t *testing.T) *miniredis.Miniredis {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	core.SetStringCacheOverrideForTest(cache.New[string](
		redisstore.NewRedis(client, store.WithExpiration(15*time.Minute))))
	t.Cleanup(func() { core.SetStringCacheOverrideForTest(nil) })
	return mr
}

// hasPrefixKey 覆盖存储键断言辅助：是否存在指定前缀的键。
func hasPrefixKey(mr *miniredis.Miniredis, prefix string) bool {
	for _, k := range mr.Keys() {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}
	return false
}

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

	tree, err := svc.Tree(ctx, &TreeRequest{})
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
	tree, err := svc.Tree(ctx, &TreeRequest{})
	require.NoError(t, err)
	require.Len(t, tree, 2)

	created, err := svc.Create(ctx, &CreateRequest{ParentID: 0, Title: "新建立即可见", Type: 1, Sort: 9, State: 1})
	require.NoError(t, err)
	require.NotZero(t, created.ID)

	// 新建后立即读树：须含新菜单（失效调用缺失时缓存命中期读旧值）
	tree, err = svc.Tree(ctx, &TreeRequest{})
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

	tree, err := new(Service).Tree(ctx, &TreeRequest{})
	require.NoError(t, err)
	require.Len(t, tree, 2)

	// 绕过 dao 停用「页面B」
	require.NoError(t, db.Exec("UPDATE menus SET state = 0 WHERE title = '页面B'").Error)

	// 缓存期：读旧值
	tree, err = new(Service).Tree(ctx, &TreeRequest{})
	require.NoError(t, err)
	assert.Len(t, tree, 2, "缓存命中期返回旧树")

	// 失效后：直查新值
	require.NoError(t, core.InvalidatePermSet(ctx))
	tree, err = new(Service).Tree(ctx, &TreeRequest{})
	require.NoError(t, err)
	assert.Len(t, tree, 1, "失效后新树（停用菜单退出）")
}

// seedMenuThreeLevels 三级链种子：三级链目录→三级链页面→三级链按钮（id 与
// sort 递增——All 自顶向下稳定序，孙节点在树构建时序上位于最后）。
func seedMenuThreeLevels(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Menu{}))
	var menuFloor uint
	db.Raw("SELECT COALESCE(MAX(id), 0) FROM menus").Scan(&menuFloor)
	cleanup := func() {
		db.Exec("DELETE FROM menus WHERE id > ?", menuFloor)
		// 菜单树缓存键按版本号派生：清库同时 bump 版本（生产写路径同款失效语义）
		_ = core.InvalidatePermSet(context.Background())
	}
	cleanup()
	t.Cleanup(cleanup)

	dir := &model.Menu{Title: "三级链目录", Type: attr.MenuTypeDirectory, Sort: 1, State: 1}
	require.NoError(t, dao.NewMenu().Create(ctx, dir))
	page := &model.Menu{Title: "三级链页面", Type: attr.MenuTypePage, Path: "/gov-l2", ParentID: dir.ID, Sort: 1, State: 1}
	require.NoError(t, dao.NewMenu().Create(ctx, page))
	btn := &model.Menu{Title: "三级链按钮", Type: attr.MenuTypeButton, ParentID: page.ID, Sort: 1, State: 1}
	require.NoError(t, dao.NewMenu().Create(ctx, btn))
}

// TestMenuTreeThreeLevels 三级树回归：深层节点不丢失（值拷贝 append 使孙节
// 点滞留指针层，物化树三级全空）。
func TestMenuTreeThreeLevels(t *testing.T) {
	seedMenuThreeLevels(t)
	ctx := context.Background()

	tree, err := new(Service).Tree(ctx, &TreeRequest{})
	require.NoError(t, err)
	var dir *MenuNode
	for i := range tree {
		if tree[i].Title == "三级链目录" {
			dir = &tree[i]
		}
	}
	require.NotNil(t, dir, "一级目录应在树中")
	require.Len(t, dir.Children, 1, "二级页面应挂一级目录")
	require.Len(t, dir.Children[0].Children, 1, "三级按钮不丢失")
	assert.Equal(t, "三级链按钮", dir.Children[0].Children[0].Title)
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

// seedMenuGovernance 用户树治理用例种子（三场景各持独立角色与用户，互不串扰）：
//
//	治理目录一(dir) ─ 治理页面A(page)   —— 仅绑叶子的祖先回溯；停用目录隐藏子树
//	治理目录二(dir)                     —— 仅绑目录的空目录裁剪
//	治理根页面(page) ─ 治理按钮甲(button) —— 未绑定非目录祖先的整链丢弃
//
// gov-b1→治理页面A（用户 811）、gov-b2→治理目录二（用户 812）、gov-b3→治理按钮甲（用户 813）。
func seedMenuGovernance(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(
		&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{},
		&model.Menu{}, &model.RoleMenu{},
	))
	var menuFloor, roleMenuFloor uint
	db.Raw("SELECT COALESCE(MAX(id), 0) FROM menus").Scan(&menuFloor)
	db.Raw("SELECT COALESCE(MAX(id), 0) FROM role_menus").Scan(&roleMenuFloor)
	cleanup := func() {
		db.Exec("DELETE FROM role_menus WHERE id > ?", roleMenuFloor)
		db.Exec("DELETE FROM menus WHERE id > ?", menuFloor)
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id IN (811, 812, 813)")
		db.Exec("DELETE FROM roles WHERE title IN ('svc-menu-gov-b1', 'svc-menu-gov-b2', 'svc-menu-gov-b3')")
		_ = core.InvalidatePermSet(context.Background())
	}
	cleanup()
	t.Cleanup(cleanup)

	dir1 := &model.Menu{Title: "治理目录一", Type: attr.MenuTypeDirectory, Sort: 1, State: 1}
	require.NoError(t, dao.NewMenu().Create(ctx, dir1))
	pageA := &model.Menu{Title: "治理页面A", Type: attr.MenuTypePage, Path: "/gov-a", ParentID: dir1.ID, Sort: 1, State: 1}
	require.NoError(t, dao.NewMenu().Create(ctx, pageA))
	dir2 := &model.Menu{Title: "治理目录二", Type: attr.MenuTypeDirectory, Sort: 2, State: 1}
	require.NoError(t, dao.NewMenu().Create(ctx, dir2))
	rootPage := &model.Menu{Title: "治理根页面", Type: attr.MenuTypePage, Path: "/gov-root", Sort: 3, State: 1}
	require.NoError(t, dao.NewMenu().Create(ctx, rootPage))
	btn := &model.Menu{Title: "治理按钮甲", Type: attr.MenuTypeButton, ParentID: rootPage.ID, Sort: 1, State: 1}
	require.NoError(t, dao.NewMenu().Create(ctx, btn))

	bind := func(roleTitle string, userID, menuID uint) {
		role := &model.Role{Title: roleTitle, State: 1}
		require.NoError(t, dao.NewRole().Create(ctx, role))
		require.NoError(t, dao.NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{{UserID: userID, RoleID: role.ID}}))
		require.NoError(t, dao.NewRoleMenu().Creates(ctx, []*model.RoleMenu{{RoleID: role.ID, MenuID: menuID}}))
	}
	bind("svc-menu-gov-b1", 811, pageA.ID)
	bind("svc-menu-gov-b2", 812, dir2.ID)
	bind("svc-menu-gov-b3", 813, btn.ID)
}

// TestMenusOfUserBackfillsEnabledAncestorsAndPrunes 用户树治理：仅绑叶子补齐
// 启用祖先目录（叶子不抬升为根）；仅绑目录无启用页面裁剪空目录；链上未绑定
// 非目录祖先整链丢弃；停用祖先目录隐藏子树。
func TestMenusOfUserBackfillsEnabledAncestorsAndPrunes(t *testing.T) {
	seedMenuGovernance(t)
	ctx := context.Background()
	svc := new(Service)

	// 仅绑叶子：祖先目录未绑且启用 → 补齐祖先链（补齐目录为唯一根）
	tree, err := svc.MenusOfUser(ctx, 811)
	require.NoError(t, err)
	require.Len(t, tree, 1, "祖先目录补齐后为唯一根，叶子不抬升为根")
	require.Equal(t, "治理目录一", tree[0].Title)
	require.Len(t, tree[0].Children, 1)
	assert.Equal(t, "治理页面A", tree[0].Children[0].Title)

	// 仅绑目录且无启用页面 → 空目录裁剪
	tree, err = svc.MenusOfUser(ctx, 812)
	require.NoError(t, err)
	assert.Empty(t, tree, "子树无启用页面的空目录应被裁剪")

	// 链上未绑定非目录祖先（页面）→ 整链丢弃（不借绑定按钮外溢页面）
	tree, err = svc.MenusOfUser(ctx, 813)
	require.NoError(t, err)
	assert.Empty(t, tree, "未绑定页面下的绑定按钮应随链隐藏")

	// 停用祖先目录 → 子树隐藏（绑定叶子不抬升为根）
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.Exec("UPDATE menus SET state = 0 WHERE title = '治理目录一'").Error)
	require.NoError(t, core.InvalidatePermSet(ctx))
	tree, err = svc.MenusOfUser(ctx, 811)
	require.NoError(t, err)
	assert.Empty(t, tree, "停用目录隐藏子树：绑定叶子随链隐藏而非抬升为根")
}

// seedMenuIncludeDisabled 含停用节点种子：在 seedMenus 的 目录一>页面A 基础上
// 补一枚挂在目录一下的停用页面。
func seedMenuIncludeDisabled(t *testing.T) (dirID uint) {
	t.Helper()
	ctx := context.Background()
	m1, _, _, _ := seedMenus(t)
	off := &model.Menu{Title: "停用页面", Type: attr.MenuTypePage, Path: "/gov-off", ParentID: m1, Sort: 2, State: 0}
	require.NoError(t, dao.NewMenu().Create(ctx, off))
	return m1
}

// TestMenuTreeIncludeDisabled 含停用视图：缺省树不含停用节点；
// includeDisabled=true 返回停用节点（state=0，不走缓存直查）；叶子 children
// 序列化为 [] 非 null。
func TestMenuTreeIncludeDisabled(t *testing.T) {
	dirID := seedMenuIncludeDisabled(t)
	ctx := context.Background()
	svc := new(Service)

	// 缺省：启用树不含停用节点
	tree, err := svc.Tree(ctx, &TreeRequest{})
	require.NoError(t, err)
	dir := findMenuNode(tree, dirID)
	require.NotNil(t, dir, "启用目录应在缺省树中")
	require.Len(t, dir.Children, 1, "停用节点不参与缺省树")
	assert.Equal(t, int8(1), dir.Children[0].State, "启用节点 state=1")

	// includeDisabled=true：含停用节点全树
	full, err := svc.Tree(ctx, &TreeRequest{IncludeDisabled: true})
	require.NoError(t, err)
	dir = findMenuNode(full, dirID)
	require.NotNil(t, dir)
	require.Len(t, dir.Children, 2, "含停用视图应挂出停用节点")
	var off *MenuNode
	for i := range dir.Children {
		if dir.Children[i].State == 0 {
			off = &dir.Children[i]
		}
	}
	require.NotNil(t, off, "停用节点应在含停用树中（state=0）")
	assert.Equal(t, "停用页面", off.Title)

	// 叶子 children 序列化为 []：空子树非 null
	leafJSON, jerr := json.Marshal(off)
	require.NoError(t, jerr)
	assert.True(t, strings.Contains(string(leafJSON), `"children":[]`), "叶子 children 应为 [] 非 null，got %s", leafJSON)
	assert.False(t, strings.Contains(string(leafJSON), "null"), "叶子 JSON 不应含 null，got %s", leafJSON)
	assert.True(t, strings.Contains(string(leafJSON), `"state":0`), "停用节点 state 应随体返回，got %s", leafJSON)
}

// findMenuNode 按 id 查树节点（测试辅助——顶层查找，命中即返回）。
func findMenuNode(nodes []MenuNode, id uint) *MenuNode {
	for i := range nodes {
		if nodes[i].ID == id {
			return &nodes[i]
		}
		if hit := findMenuNode(nodes[i].Children, id); hit != nil {
			return hit
		}
	}
	return nil
}

// seedMenuCycleGuard 守卫用例种子：守卫根目录→守卫子目录两级目录链。
func seedMenuCycleGuard(t *testing.T) (rootID, childID uint) {
	t.Helper()
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Menu{}))
	var menuFloor uint
	db.Raw("SELECT COALESCE(MAX(id), 0) FROM menus").Scan(&menuFloor)
	cleanup := func() {
		db.Exec("DELETE FROM menus WHERE id > ?", menuFloor)
		_ = core.InvalidatePermSet(context.Background())
	}
	cleanup()
	t.Cleanup(cleanup)

	root := &model.Menu{Title: "守卫根目录", Type: attr.MenuTypeDirectory, Sort: 1, State: 1}
	require.NoError(t, dao.NewMenu().Create(ctx, root))
	child := &model.Menu{Title: "守卫子目录", Type: attr.MenuTypeDirectory, ParentID: root.ID, Sort: 1, State: 1}
	require.NoError(t, dao.NewMenu().Create(ctx, child))
	return root.ID, child.ID
}

// TestMenuModifyCycleAndDeleteWithChildren 挂载点与删除守卫：移入自身子树或
// 自引用 101027、挂载父缺失 101008、删除有子节点的父 101028；无子节点删除放行。
func TestMenuModifyCycleAndDeleteWithChildren(t *testing.T) {
	rootID, childID := seedMenuCycleGuard(t)
	ctx := context.Background()
	svc := new(Service)

	// 改挂到自身后代：根目录挂到自己子目录下 → MenuParentCycle
	_, err := svc.Modify(ctx, rootID, &ModifyRequest{CreateRequest{
		ParentID: childID, Title: "守卫根目录", Type: uint8(attr.MenuTypeDirectory), Sort: 1, State: 1,
	}})
	assert.True(t, xerror.IsErrorCode(err, ecode.MenuParentCycle.Code()), "移入自身子树应拒绝，got %v", err)

	// 改挂到自身：同环守卫拦截
	_, err = svc.Modify(ctx, rootID, &ModifyRequest{CreateRequest{
		ParentID: rootID, Title: "守卫根目录", Type: uint8(attr.MenuTypeDirectory), Sort: 1, State: 1,
	}})
	assert.True(t, xerror.IsErrorCode(err, ecode.MenuParentCycle.Code()), "自引用挂载应拒绝，got %v", err)

	// 挂载父不存在 → MenusNotFound
	_, err = svc.Modify(ctx, childID, &ModifyRequest{CreateRequest{
		ParentID: 4294967295, Title: "守卫子目录", Type: uint8(attr.MenuTypeDirectory), Sort: 1, State: 1,
	}})
	assert.True(t, xerror.IsErrorCode(err, ecode.MenusNotFound.Code()), "挂载父缺失应拒绝，got %v", err)

	// 删除有子节点的父 → MenuHasChildren
	err = svc.Delete(ctx, rootID)
	assert.True(t, xerror.IsErrorCode(err, ecode.MenuHasChildren.Code()), "有子节点应拒绝删除，got %v", err)

	// 自底向上删除放行（守卫不误伤合法删除）
	require.NoError(t, svc.Delete(ctx, childID))
	require.NoError(t, svc.Delete(ctx, rootID))
}

// TestMenuCreateVisibleImmediatelyWithCache miniredis 缓存覆盖注入：建菜单前
// 预热缓存，建菜单后立即读树须含新菜单（写路径缓存失效经覆盖实例生效——
// 平台 Cache 组件未启用形态同样成立）。
func TestMenuCreateVisibleImmediatelyWithCache(t *testing.T) {
	mr := newStringCacheOverride(t)
	seedMenus(t)
	ctx := context.Background()
	svc := new(Service)

	// 预热：缓存期建立（树键落覆盖存储——覆盖在服务证据）
	tree, err := svc.Tree(ctx, &TreeRequest{})
	require.NoError(t, err)
	require.Len(t, tree, 2)
	require.True(t, hasPrefixKey(mr, "rbac:menus:tree:"), "菜单树键应写入覆盖缓存")

	created, err := svc.Create(ctx, &CreateRequest{ParentID: 0, Title: "覆盖缓存新建即显", Type: 1, Sort: 9, State: 1})
	require.NoError(t, err)
	require.NotZero(t, created.ID)

	// 建后立即读树：缓存须已失效并回填新值
	tree, err = svc.Tree(ctx, &TreeRequest{})
	require.NoError(t, err)
	found := false
	var walk func(nodes []MenuNode)
	walk = func(nodes []MenuNode) {
		for _, n := range nodes {
			if n.Title == "覆盖缓存新建即显" {
				found = true
			}
			walk(n.Children)
		}
	}
	walk(tree)
	assert.True(t, found, "缓存覆盖注入下新建菜单应立即可见（失效生效）")
}

// TestMenuEntryPermissionMustExist 菜单入口权限点存在性守卫：permissionId > 0
// 时权限点须存在且未软删（否则 101003）——入口悬空的页面在合并授权时因入口
// 不变量不可授权，建/改入口处即拒绝；permissionId=0（无入口）放行；拒绝零写。
func TestMenuEntryPermissionMustExist(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Menu{}, &model.Permission{}))
	var menuFloor uint
	db.Raw("SELECT COALESCE(MAX(id), 0) FROM menus").Scan(&menuFloor)
	cleanup := func() {
		db.Exec("DELETE FROM menus WHERE id > ?", menuFloor)
		db.Exec("DELETE FROM permissions WHERE path LIKE '/menu-entry-guard/%'")
		_ = core.InvalidatePermSet(context.Background())
	}
	cleanup()
	t.Cleanup(cleanup)
	svc := new(Service)

	entry := &model.Permission{Type: attr.PermissionTypeAPI, Title: "menu-entry-guard-live", Method: "GET", Path: "/menu-entry-guard/live", State: 1}
	gone := &model.Permission{Type: attr.PermissionTypeAPI, Title: "menu-entry-guard-deleted", Method: "GET", Path: "/menu-entry-guard/deleted", State: 1}
	require.NoError(t, dao.NewPermission().Create(ctx, entry))
	require.NoError(t, dao.NewPermission().Create(ctx, gone))
	_, err := dao.NewPermission().Delete(ctx, gone.ID)
	require.NoError(t, err)

	page := func(permissionID uint) *CreateRequest {
		return &CreateRequest{Title: "入口守卫页面", Type: uint8(attr.MenuTypePage), Path: "/menu-entry-guard/page", PermissionID: permissionID, State: 1}
	}

	// 新建：不存在的权限点 / 已软删权限点 → PermissionsNotFound，零写
	for _, bad := range []uint{99999, gone.ID} {
		_, err := svc.Create(ctx, page(bad))
		assert.True(t, xerror.IsErrorCode(err, ecode.PermissionsNotFound.Code()), "入口指向不存在的权限点（%d）应拒绝，got %v", bad, err)
	}
	var cnt int64
	require.NoError(t, db.Model(&model.Menu{}).Where("path = '/menu-entry-guard/page'").Count(&cnt).Error)
	assert.Equal(t, int64(0), cnt, "拒绝零写")

	// 新建无入口页面放行；入口改为存在的权限点放行
	created, err := svc.Create(ctx, page(0))
	require.NoError(t, err, "无入口页面放行")
	modified, err := svc.Modify(ctx, created.ID, &ModifyRequest{*page(entry.ID)})
	require.NoError(t, err, "入口改为存在的权限点放行")
	assert.Equal(t, entry.ID, modified.PermissionID)

	// 修改：入口改为不存在的权限点 / 已软删权限点 → PermissionsNotFound，现值不变
	_, err = svc.Modify(ctx, created.ID, &ModifyRequest{*page(99999)})
	assert.True(t, xerror.IsErrorCode(err, ecode.PermissionsNotFound.Code()), "入口改为不存在的权限点应拒绝，got %v", err)
	_, err = svc.Modify(ctx, created.ID, &ModifyRequest{*page(gone.ID)})
	assert.True(t, xerror.IsErrorCode(err, ecode.PermissionsNotFound.Code()), "入口改为已软删权限点应拒绝，got %v", err)
	var row model.Menu
	require.NoError(t, db.Where("id = ?", created.ID).First(&row).Error)
	assert.Equal(t, entry.ID, row.PermissionID, "拒绝零写：入口现值不变")
}

// TestMenuCreateParentMustExist 新建菜单的挂载点存在性守卫：parentId > 0 时父菜单
// 须存在且未软删（否则 101008），拒绝零写；parentId=0 挂根放行；挂在存在的父
// 节点下放行。悬挂父节点的菜单在启用树里被断链剪枝整链剔除——建挂载点处即拒。
func TestMenuCreateParentMustExist(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Menu{}))
	var menuFloor uint
	db.Raw("SELECT COALESCE(MAX(id), 0) FROM menus").Scan(&menuFloor)
	cleanup := func() {
		db.Exec("DELETE FROM menus WHERE id > ?", menuFloor)
		_ = core.InvalidatePermSet(context.Background())
	}
	cleanup()
	t.Cleanup(cleanup)
	svc := new(Service)
	const childPath = "/menu-parent-guard/child"
	child := func(parentID uint) *CreateRequest {
		return &CreateRequest{ParentID: parentID, Title: "挂载守卫子节点", Type: uint8(attr.MenuTypeDirectory), Path: childPath, State: 1}
	}

	parent, err := svc.Create(ctx, &CreateRequest{Title: "挂载守卫父节点", Type: uint8(attr.MenuTypeDirectory), State: 1})
	require.NoError(t, err)
	gone, err := svc.Create(ctx, &CreateRequest{Title: "挂载守卫已删父节点", Type: uint8(attr.MenuTypeDirectory), State: 1})
	require.NoError(t, err)
	require.NoError(t, svc.Delete(ctx, gone.ID))

	// 父节点不存在 / 已软删 → MenusNotFound，零写
	for _, bad := range []uint{99999, gone.ID} {
		_, err = svc.Create(ctx, child(bad))
		assert.True(t, xerror.IsErrorCode(err, ecode.MenusNotFound.Code()), "父菜单不存在（%d）应拒绝，got %v", bad, err)
	}
	var cnt int64
	require.NoError(t, db.Model(&model.Menu{}).Where("path = ?", childPath).Count(&cnt).Error)
	assert.Zero(t, cnt, "拒绝零写")

	// 挂在存在的父节点下放行；parentId=0 挂根放行
	under, err := svc.Create(ctx, child(parent.ID))
	require.NoError(t, err, "挂在存在的父节点下应放行")
	assert.Equal(t, parent.ID, under.ParentID)
	root, err := svc.Create(ctx, &CreateRequest{Title: "挂载守卫根节点", Type: uint8(attr.MenuTypeDirectory), State: 1})
	require.NoError(t, err, "parentId=0 挂根应放行")
	assert.Zero(t, root.ParentID)
}
