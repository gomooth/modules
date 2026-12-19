package rbac

import (
	"context"
	"strconv"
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

	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/rbac/adminapi"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
)

// 补授用例的数据面引用（权限点行按同 (method, path) 直建，不走路由同步）；
// grantRefAbsent 无对应行——解析不到的引用须跳过不计数。
const (
	grantRoleTitle = "grant-props-role"
	grantRefKept   = "GET /grant-props/kept"    // 清单内、已绑定
	grantRefOut    = "GET /grant-props/outside" // 既有绑定但不在清单——补授不得删
	grantRefNewA   = "GET /grant-props/new-a"   // 清单内、缺绑定
	grantRefAbsent = "POST /grant-props/absent" // 清单内、无权限点行（未同步）
)

// grantRefsGrant 补授清单：kept（已绑）+ new-a（缺绑）+ absent（无行）。
var grantRefsGrant = []string{grantRefKept, grantRefNewA, grantRefAbsent}

// grantSeedPermissions 补授用例的权限点行（absent 引用有意无行）。
func grantSeedPermissions(t *testing.T) map[string]uint {
	t.Helper()
	db, _ := global.Database().Get(dao.DBName())
	ids := map[string]uint{}
	for _, ref := range []string{grantRefKept, grantRefOut, grantRefNewA} {
		method, path := splitRef(ref)
		p := &model.Permission{Type: attr.PermissionTypeAPI, Title: ref, Method: method, Path: path, State: 1}
		require.NoError(t, db.Create(p).Error)
		ids[ref] = p.ID
	}
	return ids
}

// splitRef "METHOD /path" 切分（补授用例引用恒合法）。
func splitRef(ref string) (string, string) {
	for i := 0; i < len(ref); i++ {
		if ref[i] == ' ' {
			return ref[:i], ref[i+1:]
		}
	}
	return ref, ""
}

// grantResolver 内存解析回调（键 = "METHOD /path" 原样，不涉端口段归一）。
func grantResolver(ids map[string]uint) func(string, string) (uint, bool) {
	return func(method, path string) (uint, bool) {
		id, ok := ids[method+" "+path]
		return id, ok
	}
}

// grantCleanup 清理补授用例的数据面（角色/绑定/权限点行按本用例键收窄）。
func grantCleanup(t *testing.T) {
	t.Helper()
	db, _ := global.Database().Get(dao.DBName())
	db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'grant-props-%')")
	db.Exec("DELETE FROM roles WHERE title LIKE 'grant-props-%'")
	db.Exec("DELETE FROM permissions WHERE path LIKE '/grant-props/%' OR path LIKE '/admin/grant-props/%'")
}

// TestGrantPermissionsOnlyAdds DAO 补授语义：只加缺的绑定（清单 3 条中 1 条已
// 绑定、1 条新增、1 条无行跳过 → added=1）；清单外的既有绑定保留；重复执行
// 幂等 added=0；软删绑定 = 管理员显式撤销的授权，重跑不静默加回。
func TestGrantPermissionsOnlyAdds(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}))
	grantCleanup(t)
	t.Cleanup(func() { grantCleanup(t) })

	permIDs := grantSeedPermissions(t)
	resolve := grantResolver(permIDs)

	require.NoError(t, dao.NewRole().Create(ctx, &model.Role{Title: grantRoleTitle, State: 1, DataScope: attr.DataScopeAll}))
	role, err := dao.NewRole().FirstByTitle(ctx, grantRoleTitle)
	require.NoError(t, err)
	require.NoError(t, dao.NewRolePermission().Creates(ctx, []*model.RolePermission{
		{RoleID: role.ID, PermissionID: permIDs[grantRefKept]},
		{RoleID: role.ID, PermissionID: permIDs[grantRefOut]},
	}))

	bindingsOf := func() []uint {
		ids, err := dao.NewRolePermission().PermissionIDsOfRole(ctx, role.ID)
		require.NoError(t, err)
		return ids
	}

	// 首轮补授：added=1（kept 已绑、new-a 缺、absent 无行跳过）
	added, err := dao.NewRole().GrantPermissions(ctx, grantRoleTitle, grantRefsGrant, resolve)
	require.NoError(t, err)
	assert.EqualValues(t, 1, added, "只补缺失绑定：已绑定与无行引用都不计")
	assert.ElementsMatch(t,
		[]uint{permIDs[grantRefKept], permIDs[grantRefOut], permIDs[grantRefNewA]},
		bindingsOf(), "清单外既有绑定保留，缺失绑定补齐")

	// 再跑幂等：added=0，绑定集合不变
	added, err = dao.NewRole().GrantPermissions(ctx, grantRoleTitle, grantRefsGrant, resolve)
	require.NoError(t, err)
	assert.EqualValues(t, 0, added, "幂等：缺的已补齐，第二轮零新增")
	assert.ElementsMatch(t,
		[]uint{permIDs[grantRefKept], permIDs[grantRefOut], permIDs[grantRefNewA]}, bindingsOf())

	// 管理员收回（软删）后重跑：软删绑定是显式撤销的授权，补授不得静默加回
	// ——命中的引用跳过（不复活、不新建、不计新增），活跃绑定集不变
	require.NoError(t, db.Where("role_id = ? AND permission_id = ?", role.ID, permIDs[grantRefNewA]).
		Delete(&model.RolePermission{}).Error)
	added, err = dao.NewRole().GrantPermissions(ctx, grantRoleTitle, grantRefsGrant, resolve)
	require.NoError(t, err)
	assert.EqualValues(t, 0, added, "软删绑定不静默加回：跳过不计新增")
	assert.ElementsMatch(t,
		[]uint{permIDs[grantRefKept], permIDs[grantRefOut]}, bindingsOf(),
		"软删绑定不复活：活跃绑定集维持撤销后形态")
}

// TestGrantPermissionsRoleMissing 角色不存在（含软删）→ (0, nil) 静默跳过——
// 补授是存量角色的保守动作，不为缺失角色建行。
func TestGrantPermissionsRoleMissing(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}))
	grantCleanup(t)
	t.Cleanup(func() { grantCleanup(t) })

	permIDs := grantSeedPermissions(t)
	resolve := grantResolver(permIDs)

	// 角色从未存在
	added, err := dao.NewRole().GrantPermissions(ctx, "grant-props-absent-role", grantRefsGrant, resolve)
	require.NoError(t, err, "角色不存在是跳过而非错误")
	assert.EqualValues(t, 0, added)

	// 角色已被软删（按名命中不到未删行）
	role := &model.Role{Title: "grant-props-deleted", State: 1, DataScope: attr.DataScopeAll}
	require.NoError(t, dao.NewRole().Create(ctx, role))
	_, err = dao.NewRole().Delete(ctx, role.ID)
	require.NoError(t, err)
	added, err = dao.NewRole().GrantPermissions(ctx, "grant-props-deleted", grantRefsGrant, resolve)
	require.NoError(t, err)
	assert.EqualValues(t, 0, added)
	var cnt int64
	require.NoError(t, db.Model(&model.RolePermission{}).Where("role_id = ?", role.ID).Count(&cnt).Error)
	assert.EqualValues(t, 0, cnt, "软删角色不补绑定")
}

// TestGrantPresetPermissionsCommand 命令端到端：内嵌权限点同步（与
// rbac:sync-permissions 同源）→ 种子清单汇总 → 逐角色补缺 → 权限集缓存失效。
// 库中角色已存在且清单 2 条缺 1 → 返回 map{role:1}；缓存版本号经覆盖缓存
// 留痕（版本号 bump 即全失效）。种子与同步互斥经进程内空闲锁桩（不占真实
// 分布式锁——并行跑的包同键互斥会偶发被他持）。
func TestGrantPresetPermissionsCommand(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}))

	resetDefaultSeeds()
	t.Cleanup(resetDefaultSeeds)

	// 缓存覆盖注入（miniredis）：平台 Cache 未启用形态下缓存路径同样可验证
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	core.SetStringCacheOverrideForTest(cache.New[string](
		redisstore.NewRedis(client, store.WithExpiration(15*time.Minute))))
	t.Cleanup(func() { core.SetStringCacheOverrideForTest(nil) })

	// 管理端路由登记（命令内嵌同步的数据源——与装配期同形）
	registry.ResetForTest()
	t.Cleanup(registry.ResetForTest)
	registry.RegisterRoutes(registry.PortAdmin, adminapi.Register)
	injectLockStub(t, false)

	const cmdRoleTitle = "grant-preset-role"
	// 权限点行按本用例自建的范围清理：以内嵌同步前的最大 id 为基线，只删
	// 基线之后新立的行（本轮同步入库的本模块管理端路由权限点），不再按
	// 路径宽匹配——其他来源、其他用例的权限点行不受波及。基线口径下起点
	// 的 pre-clean 恒删 0 行：此前靠路径清扫兜底的「异常中断未及清理的
	// 残留行」改由同步自愈——同 (method, path) 定位既有点照常复用，真重复
	// 由 ConvergeDuplicateAPIPoints 收敛，不依赖测试兜底
	var permFloor uint
	require.NoError(t, db.Raw("SELECT COALESCE(MAX(id), 0) FROM permissions").Scan(&permFloor).Error)
	cleanup := func() {
		db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title = ?)", cmdRoleTitle)
		db.Exec("DELETE FROM roles WHERE title = ?", cmdRoleTitle)
		db.Exec("DELETE FROM permissions WHERE id > ?", permFloor)
		_ = core.InvalidatePermSet(context.Background())
	}
	cleanup()
	t.Cleanup(cleanup)

	// 存量库形态：路由权限点已同步入库（启动钩子做过）、预置角色已建且清单
	// 2 条只绑了 1 条
	RegisterDefaultSeed(defaultSeedStub{roles: []model.RoleSeed{{
		Title: cmdRoleTitle, DataScope: attr.DataScopeAll,
		Permissions: []string{seedRefRoleListDir, seedRefRoleSaveDom},
	}}})
	_, err := core.SyncPermissions(ctx, core.MountAdminRoutes)
	require.NoError(t, err)
	entry := syncedPermission(t, db, "GET", "/rbac/roles")
	save := syncedPermission(t, db, "POST", "/rbac/roles")
	require.NoError(t, dao.NewRole().Create(ctx, &model.Role{Title: cmdRoleTitle, State: 1, DataScope: attr.DataScopeAll}))
	created, err := dao.NewRole().FirstByTitle(ctx, cmdRoleTitle)
	require.NoError(t, err)
	require.NoError(t, dao.NewRolePermission().Creates(ctx, []*model.RolePermission{
		{RoleID: created.ID, PermissionID: entry.ID},
	}))

	verBefore := permVerOf(t, mr)

	// 命令执行：角色缺 1 → map{role:1}；缓存版本号 bump（写路径失效留痕）
	added, err := GrantPresetPermissions(ctx)
	require.NoError(t, err)
	require.Len(t, added, 1, "只汇总登记种子的预置角色")
	assert.EqualValues(t, 1, added[cmdRoleTitle], "缺 1 补 1")
	assert.ElementsMatch(t, []uint{entry.ID, save.ID}, seedRolePermissionIDs(t, db, cmdRoleTitle),
		"缺失绑定补齐")
	assert.Greater(t, permVerOf(t, mr), verBefore, "权限集缓存版本号 bump（全失效）")

	// 再跑幂等：绑定已齐 → map{role:0}
	added, err = GrantPresetPermissions(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 0, added[cmdRoleTitle], "幂等：第二轮零新增")
}

// TestGrantPresetPermissionsCommandSyncOccupied 命令端到端的占用分支：真实
// 装配（Module.Register）登记的命令闭包在占锁形态下——内嵌同步取锁即被他持
// （占用态锁桩，不触库、不触缓存），闭包把 core.ErrSyncOccupied 折算为
// ecode.SyncOccupied 业务码上抛。
func TestGrantPresetPermissionsCommandSyncOccupied(t *testing.T) {
	ctx := context.Background()

	// 真实装配：命令闭包与运行期同源，经 registry.CommandByName 取走
	registry.ResetForTest()
	t.Cleanup(registry.ResetForTest)
	Module.Register()

	stub := injectLockStub(t, true)

	cmd, ok := registry.CommandByName("rbac:grant-preset-permissions")
	require.True(t, ok, "补授命令应已登记")
	err := cmd.Run(ctx, nil)
	require.Error(t, err, "锁被他持命令应报错而非静默成功")
	assert.True(t, stub.tried, "占用报错须确经取锁（区分无登记早退与进程内互斥降级）")
	// XCode 本身不是 error：以同码哨兵经 errors.Is 匹配（闭包折算分支的输出形态）
	assert.ErrorIs(t, err, xerror.NewXCode(ecode.SyncOccupied), "命令端到端应折算为同步占用业务码")
}

// permVerOf 读取覆盖缓存中的权限集版本号（键形态见 core permset 缓存约定）。
// 缺失键 mr.Get 报错而非视为 0——用例能过靠清理里的 InvalidatePermSet 先行
// 种入版本键（基线读取依赖该次失效先行执行）；断言语义是版本号严格递增
// （bump 即全失效），不锚定具体值。
func permVerOf(t *testing.T, mr *miniredis.Miniredis) int {
	t.Helper()
	v, err := mr.Get("rbac:perm:ver")
	require.NoError(t, err)
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	require.NoError(t, err)
	return n
}
