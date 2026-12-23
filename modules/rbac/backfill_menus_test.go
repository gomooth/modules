package rbac

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/eko/gocache/lib/v4/cache"
	"github.com/eko/gocache/lib/v4/store"
	redisstore "github.com/eko/gocache/store/redis/v4"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
)

// 菜单补种用例的种子树（path 以 /bm- 前缀收窄清理面）：bmRoot 目录模拟存量库
// 既有行（管理员改过名），其余为基线后增的缺失节点。
const (
	bmRootDir   = "/bm-root"        // 存量行：存在即跳过、管理员改名不覆盖
	bmPage      = "/bm-root/page"   // 缺行页面：入口权限点可解析
	bmNoPerm    = "/bm-root/noperm" // 缺行页面：入口无权限点行（未同步）→ 落 0
	bmTopPage   = "/bm-top"         // 缺行根级页面
	bmDeleted   = "/bm-deleted"     // 软删行：不复活、不重建
	bmDelParent = "/bm-del-parent"  // 软删目录：子树整体跳过（不挂到已删父下）
	bmDelChild  = "/bm-del-parent/child"
	bmBtn       = "/bm-btn" // 空 path 节点（按钮级）：无法按 path 幂等匹配，不补
)

// bmPagePerm 可解析的页面入口权限点引用（权限点行由用例直建）。
const bmPagePerm = "GET /bm/ref/page"

// bmSeedTree 补种用例的种子树（覆盖：根级缺行 / 目录下缺行 / 入口无行 /
// 存量行 / 软删行 / 软删父下的缺行子 / 空 path 节点）。
func bmSeedTree() []model.MenuSeed {
	return []model.MenuSeed{
		{Title: "bm-top", Type: attr.MenuTypePage, Path: bmTopPage, Sort: 5},
		{
			Title: "bm-root", Type: attr.MenuTypeDirectory, Path: bmRootDir, Sort: 6,
			Children: []model.MenuSeed{
				{Title: "bm-page", Type: attr.MenuTypePage, Path: bmPage, Permission: bmPagePerm, Sort: 1},
				{Title: "bm-noperm", Type: attr.MenuTypePage, Path: bmNoPerm, Permission: "GET /bm/ref/absent", Sort: 2},
				{Title: "bm-btn", Type: attr.MenuTypeButton, Path: "", Sort: 3},
			},
		},
		{Title: "bm-deleted", Type: attr.MenuTypePage, Path: bmDeleted, Sort: 7},
		{
			Title: "bm-del-parent", Type: attr.MenuTypeDirectory, Path: bmDelParent, Sort: 8,
			Children: []model.MenuSeed{
				{Title: "bm-del-child", Type: attr.MenuTypePage, Path: bmDelChild, Sort: 1},
			},
		},
	}
}

// bmMenuByPath 按 path 取未删菜单行。
func bmMenuByPath(t *testing.T, db *gorm.DB, path string) model.Menu {
	t.Helper()
	var m model.Menu
	require.NoError(t, db.Where("path = ?", path).First(&m).Error, "菜单行应存在：%s", path)
	return m
}

// bmCleanup 清理补种用例的数据面（菜单/角色/绑定按 /bm- 与 /bm/ref 键收窄）。
func bmCleanup(t *testing.T) {
	t.Helper()
	db, _ := global.Database().Get(dao.DBName())
	db.Exec("DELETE FROM role_menus WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'bm-%')")
	db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'bm-%')")
	db.Exec("DELETE FROM roles WHERE title LIKE 'bm-%'")
	db.Exec("DELETE FROM menus WHERE path LIKE '/bm%'")
	db.Exec("DELETE FROM permissions WHERE path LIKE '/bm/%'")
	_ = core.InvalidatePermSet(context.Background())
}

// TestMenuBackfillMissing DAO 补种语义：按 path 含软删逐节点幂等补建缺失行
// （存量行跳过且管理员改名不覆盖、软删行不复活不重建、软删父下子树整体跳过、
// 空 path 节点不补）；页面入口经回调解析落值、无行落 0 不阻断；重复执行幂等
// 零新增。
func TestMenuBackfillMissing(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Menu{}, &model.Permission{}))
	bmCleanup(t)
	t.Cleanup(func() { bmCleanup(t) })

	// 存量库形态：目录行已在（管理员改过名——补种不得覆盖）；软删行两枚
	root := &model.Menu{ParentID: 0, Title: "管理员改名", Type: attr.MenuTypeDirectory, Path: bmRootDir, Sort: 6, State: 1}
	require.NoError(t, dao.NewMenu().Create(ctx, root))
	deleted := &model.Menu{ParentID: 0, Title: "bm-deleted", Type: attr.MenuTypePage, Path: bmDeleted, Sort: 7, State: 1}
	require.NoError(t, dao.NewMenu().Create(ctx, deleted))
	_, err := dao.NewMenu().Delete(ctx, deleted.ID)
	require.NoError(t, err)
	delParent := &model.Menu{ParentID: 0, Title: "bm-del-parent", Type: attr.MenuTypeDirectory, Path: bmDelParent, Sort: 8, State: 1}
	require.NoError(t, dao.NewMenu().Create(ctx, delParent))
	_, err = dao.NewMenu().Delete(ctx, delParent.ID)
	require.NoError(t, err)

	perm := &model.Permission{Type: attr.PermissionTypeAPI, Title: bmPagePerm, Method: "GET", Path: "/bm/ref/page", State: 1}
	require.NoError(t, db.Create(perm).Error)
	resolve := grantResolver(map[string]uint{bmPagePerm: perm.ID})

	// 首轮补种：三枚缺行建出（根级页面、目录下两页面）；存量行/软删行/软删
	// 父下的子/空 path 节点全部跳过
	created, err := dao.NewMenu().BackfillMissing(ctx, bmSeedTree(), resolve)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{bmTopPage, bmPage, bmNoPerm}, created, "只补缺失行：存量/软删/空 path 节点不计")

	top := bmMenuByPath(t, db, bmTopPage)
	assert.EqualValues(t, 0, top.ParentID, "根级页面挂根")
	assert.EqualValues(t, 1, top.State, "建行恒启用态")
	page := bmMenuByPath(t, db, bmPage)
	assert.Equal(t, root.ID, page.ParentID, "页面挂在既有目录行下")
	assert.Equal(t, perm.ID, page.PermissionID, "页面入口经解析落值")
	noperm := bmMenuByPath(t, db, bmNoPerm)
	assert.Equal(t, root.ID, noperm.ParentID)
	assert.EqualValues(t, 0, noperm.PermissionID, "入口无权限点行落 0 不阻断")

	kept := bmMenuByPath(t, db, bmRootDir)
	assert.Equal(t, root.ID, kept.ID, "存量行不重建")
	assert.Equal(t, "管理员改名", kept.Title, "管理员改名不覆盖")
	var cnt int64
	require.NoError(t, db.Unscoped().Model(&model.Menu{}).Where("path = ?", bmDeleted).Count(&cnt).Error)
	assert.EqualValues(t, 1, cnt, "软删行不复活不重建")
	require.NoError(t, db.Unscoped().Model(&model.Menu{}).Where("path = ?", bmDelChild).Count(&cnt).Error)
	assert.EqualValues(t, 0, cnt, "软删父下的缺行子不补（不挂到已删父下）")
	require.NoError(t, db.Unscoped().Model(&model.Menu{}).Where("path = ?", bmBtn).Count(&cnt).Error)
	assert.EqualValues(t, 0, cnt, "空 path 节点无法按 path 幂等匹配，不补")

	// 再跑幂等：零新增，行集不变
	created, err = dao.NewMenu().BackfillMissing(ctx, bmSeedTree(), resolve)
	require.NoError(t, err)
	assert.Empty(t, created, "幂等：缺的已补齐，第二轮零新增")
}

// TestGrantMenusOnlyAdds DAO 补绑语义：只加缺的菜单绑定（已有不重复、清单外
// 既有绑定不动）；软删绑定 = 管理员显式解绑，重跑不静默加回；解析不到的菜单
// 引用跳过；重复执行幂等零新增；角色不存在（含软删）静默跳过。
func TestGrantMenusOnlyAdds(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Menu{}, &model.RoleMenu{}))
	bmCleanup(t)
	t.Cleanup(func() { bmCleanup(t) })

	const bmRoleTitle = "bm-grant-role"
	const (
		bmMenuKept    = "/bm-g/kept"    // 清单内、已绑定
		bmMenuOut     = "/bm-g/out"     // 既有绑定但不在清单——补绑不得删
		bmMenuNew     = "/bm-g/new"     // 清单内、缺绑定
		bmMenuRevoked = "/bm-g/revoked" // 绑定被软删（显式解绑）——不回填
		bmMenuAbsent  = "/bm-g/absent"  // 无菜单行（解析不到）
	)
	ids := map[string]uint{}
	for _, p := range []string{bmMenuKept, bmMenuOut, bmMenuNew, bmMenuRevoked} {
		m := &model.Menu{ParentID: 0, Title: p, Type: attr.MenuTypePage, Path: p, Sort: 1, State: 1}
		require.NoError(t, dao.NewMenu().Create(ctx, m))
		ids[p] = m.ID
	}
	resolve := func(path string) (uint, bool) {
		id, ok := ids[path]
		return id, ok
	}
	refs := []string{bmMenuKept, bmMenuNew, bmMenuRevoked, bmMenuAbsent}

	require.NoError(t, dao.NewRole().Create(ctx, &model.Role{Title: bmRoleTitle, State: 1, DataScope: attr.DataScopeAll}))
	role, err := dao.NewRole().FirstByTitle(ctx, bmRoleTitle)
	require.NoError(t, err)
	require.NoError(t, dao.NewRoleMenu().Creates(ctx, []*model.RoleMenu{
		{RoleID: role.ID, MenuID: ids[bmMenuKept]},
		{RoleID: role.ID, MenuID: ids[bmMenuOut]},
		{RoleID: role.ID, MenuID: ids[bmMenuRevoked]},
	}))
	require.NoError(t, db.Where("role_id = ? AND menu_id = ?", role.ID, ids[bmMenuRevoked]).
		Delete(&model.RoleMenu{}).Error)

	bindingsOf := func() []uint {
		return seedRoleMenuIDs(t, db, bmRoleTitle)
	}

	// 首轮补绑：added=1（kept 已绑、new 缺、revoked 软删跳过、absent 无行跳过）
	added, err := dao.NewRole().GrantMenus(ctx, bmRoleTitle, refs, resolve)
	require.NoError(t, err)
	assert.EqualValues(t, 1, added, "只补缺失绑定：已绑定、已解绑与无行引用都不计")
	assert.ElementsMatch(t, []uint{ids[bmMenuKept], ids[bmMenuOut], ids[bmMenuNew]}, bindingsOf(),
		"清单外既有绑定保留，缺失绑定补齐")

	// 再跑幂等：added=0，绑定集合不变
	added, err = dao.NewRole().GrantMenus(ctx, bmRoleTitle, refs, resolve)
	require.NoError(t, err)
	assert.EqualValues(t, 0, added, "幂等：缺的已补齐，第二轮零新增")
	assert.ElementsMatch(t, []uint{ids[bmMenuKept], ids[bmMenuOut], ids[bmMenuNew]}, bindingsOf())

	// 角色不存在（含软删）→ (0, nil) 静默跳过
	added, err = dao.NewRole().GrantMenus(ctx, "bm-grant-absent-role", refs, resolve)
	require.NoError(t, err, "角色不存在是跳过而非错误")
	assert.EqualValues(t, 0, added)
	ghost := &model.Role{Title: "bm-grant-deleted-role", State: 1, DataScope: attr.DataScopeAll}
	require.NoError(t, dao.NewRole().Create(ctx, ghost))
	_, err = dao.NewRole().Delete(ctx, ghost.ID)
	require.NoError(t, err)
	added, err = dao.NewRole().GrantMenus(ctx, "bm-grant-deleted-role", refs, resolve)
	require.NoError(t, err)
	assert.EqualValues(t, 0, added, "软删角色不补绑定")
}

// TestBackfillMenusCommand 命令端到端（存量库形态）：内嵌权限点增量同步 →
// 种子菜单树按 path 补种缺失行 → 预置角色菜单绑定补齐 → 权限集缓存版本号
// bump（菜单缓存同键空间全失效）→ 再跑幂等零新增。
func TestBackfillMenusCommand(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.Menu{}, &model.RoleMenu{}))

	ResetDefaultDataForTest()
	t.Cleanup(ResetDefaultDataForTest)

	// 缓存覆盖注入（miniredis）：平台 Cache 未启用形态下缓存版本号同样可验证
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	core.SetStringCacheOverrideForTest(cache.New[string](
		redisstore.NewRedis(client, store.WithExpiration(15*time.Minute))))
	t.Cleanup(func() { core.SetStringCacheOverrideForTest(nil) })

	// 管理端路由登记（命令内嵌同步的数据源——与装配期同形）：走真实装配
	// Module.Register（面与命令一次登记齐；闭包冒烟轮经 CommandByName 取命令）；
	// 同步互斥经进程内空闲锁桩（不占真实分布式锁——并行跑的包同键互斥会偶发
	// 被他持）
	registry.ResetForTest()
	t.Cleanup(registry.ResetForTest)
	Module.Register()
	injectLockStub(t, false)

	const bmCmdRole = "bm-cmd-role"
	// 权限点行按本用例自建的范围清理：以内嵌同步前的最大 id 为基线，只删基线
	// 之后新立的行（本轮同步入库的本模块管理端路由权限点），不按路径宽匹配
	// ——其他来源、其他用例的权限点行不受波及（与补授用例同口径）
	var permFloor uint
	require.NoError(t, db.Raw("SELECT COALESCE(MAX(id), 0) FROM permissions").Scan(&permFloor).Error)
	cleanup := func() {
		bmCleanup(t)
		db.Exec("DELETE FROM role_menus WHERE role_id IN (SELECT id FROM roles WHERE title = ?)", bmCmdRole)
		db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title = ?)", bmCmdRole)
		db.Exec("DELETE FROM roles WHERE title = ?", bmCmdRole)
		db.Exec("DELETE FROM permissions WHERE id > ?", permFloor)
		_ = core.InvalidatePermSet(context.Background())
	}
	cleanup()
	t.Cleanup(cleanup)

	// 存量库形态：菜单基线已建（目录行在、基线后增页面缺）、预置角色已建
	// （菜单绑定不含基线后增页面——建行尚不存在，绑定无从谈起）
	RegisterDefaultSeed(defaultSeedStub{
		menus: []model.MenuSeed{{
			Title: "bm-cmd-root", Type: attr.MenuTypeDirectory, Path: "/bm-cmd-root", Sort: 1,
			Children: []model.MenuSeed{
				{Title: "bm-cmd-page", Type: attr.MenuTypePage, Path: "/bm-cmd/page", Permission: seedRefRoleListDir, Sort: 1},
			},
		}},
		roles: []model.RoleSeed{{
			Title: bmCmdRole, DataScope: attr.DataScopeAll,
			Menus:       []string{"/bm-cmd-root", "/bm-cmd/page"},
			Permissions: []string{seedRefRoleListDir},
		}},
	})
	cmdRoot := &model.Menu{ParentID: 0, Title: "bm-cmd-root", Type: attr.MenuTypeDirectory, Path: "/bm-cmd-root", Sort: 1, State: 1}
	require.NoError(t, dao.NewMenu().Create(ctx, cmdRoot))
	require.NoError(t, dao.NewRole().Create(ctx, &model.Role{Title: bmCmdRole, State: 1, DataScope: attr.DataScopeAll}))
	cmdRole, err := dao.NewRole().FirstByTitle(ctx, bmCmdRole)
	require.NoError(t, err)
	require.NoError(t, dao.NewRoleMenu().Creates(ctx, []*model.RoleMenu{
		{RoleID: cmdRole.ID, MenuID: cmdRoot.ID}, // 存量库既有绑定：目录行已绑
	}))

	// 种子锁被他持：整段跳过而非报错（与默认数据种子同款——补种与基线建线写
	// 同一张菜单表，两实例并发补种的「读-建」窗口无唯一索引兜底，须同锁互斥）；
	// 确经取锁（计数桩）、零写入
	busy := injectLockStub(t, true)
	res, err := BackfillMenus(ctx)
	require.NoError(t, err, "种子锁被他持应跳过而非报错")
	assert.True(t, busy.tried, "占用跳过须确经取锁（返回 nil 源自占用而非无登记早退）")
	assert.Empty(t, res.CreatedMenus, "锁被他持零补建")
	assert.Empty(t, res.GrantedMenus, "锁被他持零补绑")
	var bmCnt int64
	require.NoError(t, db.Model(&model.Menu{}).Where("path LIKE '/bm-cmd%'").Count(&bmCnt).Error)
	assert.EqualValues(t, 1, bmCnt, "锁被他持零写入（仅存量目录行）")
	injectLockStub(t, false)

	verBefore := permVerOf(t, mr)

	// 命令执行：缺行页面补建（入口经解析落值）、角色菜单绑定补齐；缓存版本号 bump
	res, err = BackfillMenus(ctx)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"/bm-cmd/page"}, res.CreatedMenus, "基线后增页面补建")
	assert.EqualValues(t, 1, res.GrantedMenus[bmCmdRole], "缺 1 绑 1（目录行已绑不计）")
	entry := syncedPermission(t, db, "GET", "/rbac/roles")
	page := bmMenuByPath(t, db, "/bm-cmd/page")
	assert.Equal(t, cmdRoot.ID, page.ParentID, "页面挂存量目录行下")
	assert.Equal(t, entry.ID, page.PermissionID, "页面入口经解析落值")
	assert.ElementsMatch(t, []uint{cmdRoot.ID, page.ID}, seedRoleMenuIDs(t, db, bmCmdRole), "缺失绑定补齐")
	assert.Greater(t, permVerOf(t, mr), verBefore, "权限集缓存版本号 bump（菜单缓存同键空间全失效）")

	// 再跑幂等：零补建、零补绑；出口汇总日志空转同样留痕（与补授命令同口径）
	logs := captureLogs(t)
	res, err = BackfillMenus(ctx)
	require.NoError(t, err)
	assert.Empty(t, res.CreatedMenus, "幂等：第二轮零补建")
	assert.EqualValues(t, 0, res.GrantedMenus[bmCmdRole], "幂等：第二轮零补绑")
	require.Len(t, res.GrantedMenus, 1, "清单角色全在集内（零补绑亦计 0）")
	assert.True(t, logHas(logs, "INFO", "menus backfilled summary"), "空转出口同样打汇总行")

	// 第三轮走命令闭包（真实装配登记的命令经 CommandByName 取走）：两段运维
	// 契约日志键经闭包输出——实现体直跑（前两轮）测不到闭包的折算与明细段
	cmd, ok := registry.CommandByName("rbac:backfill-menus")
	require.True(t, ok, "补种命令应已登记")
	logsCmd := captureLogs(t)
	require.NoError(t, cmd.Run(ctx, nil))
	assert.True(t, logHas(logsCmd, "INFO", "menus backfilled summary"), "闭包路径汇总键照用")
	assert.True(t, logHas(logsCmd, "INFO", "preset menu bindings granted"), "闭包逐角色明细键照用（零补绑轮 added=0 亦留痕）")
}
