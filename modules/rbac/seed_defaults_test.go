package rbac

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/gomooth/locker"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/rbac/adminapi"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
)

// defaultSeedStub 测试种子（菜单树 + 预置角色）。
type defaultSeedStub struct {
	menus []model.MenuSeed
	roles []model.RoleSeed
}

func (s defaultSeedStub) MenuTree() []model.MenuSeed  { return s.menus }
func (s defaultSeedStub) RoleSeeds() []model.RoleSeed { return s.roles }

// lockStub 计数锁桩：tried 记录 TryLock 是否被调用——无登记早退与占用跳过
// 都返回 nil，只能以「是否取过锁」区分；occupied 时恒报被他持，空闲时取锁
// 恒成功、解锁空操作。
type lockStub struct {
	locker.ILocker
	tried    bool
	occupied bool
}

func (s *lockStub) TryLock(context.Context, string) error {
	s.tried = true
	if s.occupied {
		return locker.ErrLockOccupied
	}
	return nil
}

func (s *lockStub) UnLock(context.Context, string) error { return nil }

// injectLockStub 注入锁桩（t.Cleanup 恢复缺省 locker；occupied=true 恒报被他持、
// false 取锁恒成功），返回桩以便断言取锁事实。
func injectLockStub(t *testing.T, occupied bool) *lockStub {
	t.Helper()
	s := &lockStub{occupied: occupied}
	core.SetSyncLockerForTest(func() (locker.ILocker, error) { return s, nil })
	t.Cleanup(func() { core.SetSyncLockerForTest(nil) })
	return s
}

// captureLogs 捕获默认 logger 的 INFO 及以上日志到缓冲（t.Cleanup 恢复）；
// JSON 形态便于按级别断言——稳态提示与告警须可区分。
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	logs := &bytes.Buffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return logs
}

// logHas 缓冲日志中是否存在指定级别（slog 级别名：INFO/WARN/ERROR）且消息含
// 指定子串的记录。
func logHas(logs *bytes.Buffer, level, msgPart string) bool {
	var rec struct {
		Level string `json:"level"`
		Msg   string `json:"msg"`
	}
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		if line == "" {
			continue
		}
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			continue
		}
		if rec.Level == level && strings.Contains(rec.Msg, msgPart) {
			return true
		}
	}
	return false
}

// resetDefaultSeeds 清空包级种子登记态（t.Cleanup 复位）。
func resetDefaultSeeds() {
	defaultSeedsMu.Lock()
	defaultSeeds = nil
	defaultSeedsMu.Unlock()
}

// 管理端路由的引用形态：目录隔离（含 /admin 端口段）与域名隔离——权限点行
// 由同步入库，落库形态随部署的端口隔离配置，解析须两形态都命中。
const (
	seedRefRoleListDir = "GET /admin/rbac/roles"
	seedRefRoleSaveDom = "POST /rbac/roles"
	seedRefMenuListDir = "GET /admin/rbac/menus"
	seedRefBogus       = "GET /rbac/seed-defaults/absent"
)

// 预置角色的菜单引用（菜单前端路由 path）：页面与目录各一 + 一个缺行引用。
const (
	seedMenuRefPage  = "/seed-defaults/page"
	seedMenuRefRoot  = "/seed-defaults"
	seedMenuRefBogus = "/seed-defaults/absent"
)

// sampleSeed 第一份种子：目录 > 页面（入口为角色列表路由）+ 预置角色（两形态
// 各一引用 + 一个未解析引用；菜单绑定页面与目录各一 + 一个缺行引用）。
func sampleSeed(roleTitle string) defaultSeedStub {
	return defaultSeedStub{
		menus: []model.MenuSeed{{
			Title: "seed-defaults-root", Type: attr.MenuTypeDirectory, Path: seedMenuRefRoot, Sort: 1,
			Children: []model.MenuSeed{
				{Title: "seed-defaults-page", Type: attr.MenuTypePage, Path: seedMenuRefPage, Permission: seedRefRoleListDir, Sort: 1},
			},
		}},
		roles: []model.RoleSeed{{
			Title: roleTitle, Remark: "seed", DataScope: attr.DataScopeSelfDept,
			Menus:       []string{seedMenuRefPage, seedMenuRefRoot, seedMenuRefBogus},
			Permissions: []string{seedRefRoleListDir, seedRefRoleSaveDom, seedRefBogus},
		}},
	}
}

// secondSeed 第二份种子：另一棵菜单树（入口为菜单列表路由）+ 另一预置角色
// ——多份种子的菜单树须一并落库。
func secondSeed() defaultSeedStub {
	return defaultSeedStub{
		menus: []model.MenuSeed{{
			Title: "seed-defaults-root-b", Type: attr.MenuTypeDirectory, Path: "/seed-defaults-b", Sort: 2,
			Children: []model.MenuSeed{
				{Title: "seed-defaults-page-b", Type: attr.MenuTypePage, Path: "/seed-defaults-b/page", Permission: seedRefMenuListDir, Sort: 1},
			},
		}},
		roles: []model.RoleSeed{{
			Title: "seed-defaults-role-b", DataScope: attr.DataScopeAll, Permissions: []string{seedRefMenuListDir},
		}},
	}
}

// seedSnapshot 本用例数据面的行数快照（幂等/零写入断言用）：菜单含软删、
// 预置角色含软删、预置角色的权限绑定与菜单绑定。
type seedSnapshot struct {
	menus        int64
	roles        int64
	bindings     int64
	menuBindings int64
}

func takeSeedSnapshot(t *testing.T, db *gorm.DB) seedSnapshot {
	t.Helper()
	var s seedSnapshot
	require.NoError(t, db.Unscoped().Model(&model.Menu{}).Count(&s.menus).Error)
	require.NoError(t, db.Unscoped().Model(&model.Role{}).Where("title LIKE 'seed-defaults-%'").Count(&s.roles).Error)
	require.NoError(t, db.Model(&model.RolePermission{}).
		Where("role_id IN (SELECT id FROM roles WHERE title LIKE 'seed-defaults-%')").Count(&s.bindings).Error)
	require.NoError(t, db.Model(&model.RoleMenu{}).
		Where("role_id IN (SELECT id FROM roles WHERE title LIKE 'seed-defaults-%')").Count(&s.menuBindings).Error)
	return s
}

// syncedPermission 按方法与两形态路径取同步出的权限点行（apiPath 为去端口段形态）。
func syncedPermission(t *testing.T, db *gorm.DB, method, apiPath string) model.Permission {
	t.Helper()
	var p model.Permission
	require.NoError(t, db.Where("method = ? AND path IN ?", method, []string{"/admin" + apiPath, apiPath}).First(&p).Error,
		"同步应已把管理端路由入库为权限点：%s %s", method, apiPath)
	return p
}

// seedRoleCount 指定标题的预置角色行数（含软删）。
func seedRoleCount(t *testing.T, db *gorm.DB, title string) int64 {
	t.Helper()
	var cnt int64
	require.NoError(t, db.Unscoped().Model(&model.Role{}).Where("title = ?", title).Count(&cnt).Error)
	return cnt
}

// seedRolePermissionIDs 预置角色（按标题）的权限点绑定 id 集。
func seedRolePermissionIDs(t *testing.T, db *gorm.DB, title string) []uint {
	t.Helper()
	var role model.Role
	require.NoError(t, db.Where("title = ?", title).First(&role).Error)
	var ids []uint
	require.NoError(t, db.Model(&model.RolePermission{}).Where("role_id = ?", role.ID).Pluck("permission_id", &ids).Error)
	return ids
}

// seedRoleMenuIDs 预置角色（按标题）的菜单绑定 id 集。
func seedRoleMenuIDs(t *testing.T, db *gorm.DB, title string) []uint {
	t.Helper()
	var role model.Role
	require.NoError(t, db.Where("title = ?", title).First(&role).Error)
	var ids []uint
	require.NoError(t, db.Model(&model.RoleMenu{}).Where("role_id = ?", role.ID).Pluck("menu_id", &ids).Error)
	return ids
}

// TestSeedDefaultsRunsOnlyWithSeeds 默认数据种子钩子：无登记空转（不取锁——
// 以计数锁桩判别、不同步、零写入、零日志）；登记多份种子后权限点同步 + 全部
// 菜单树聚合一次落库 + 预置角色落库，未解析引用告警；再跑幂等零变更、管理员
// 改动不被覆盖、基线因表非空跳过只记 Info 提示（稳态预期行为，每次重启都
// 发生，不得告警）；锁被他持返回 nil 不写库（确经取锁；换空闲桩重跑才落库）；
// super 保留名的角色种子拒建。种子与同步互斥全程经进程内锁桩，不占真实
// 分布式锁（并行跑的包同键互斥会偶发被他持）。
func TestSeedDefaultsRunsOnlyWithSeeds(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{},
		&model.Menu{}, &model.RoleMenu{}))

	resetDefaultSeeds()
	t.Cleanup(resetDefaultSeeds)
	// 菜单基线以「含软删全表计数」为已初始化判据——本包仅本用例写菜单表，
	// 硬清空即回到首启形态；角色与绑定按本用例键清理；内嵌同步入库的权限点行
	// （本模块管理端路由）按 API 路径的两种端口隔离形态收窄清理，不触碰其他
	// 来源的权限点行。
	cleanup := func() {
		db.Exec("DELETE FROM menus")
		db.Exec("DELETE FROM role_menus WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'seed-defaults-%')")
		db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'seed-defaults-%')")
		db.Exec("DELETE FROM roles WHERE title LIKE 'seed-defaults-%'")
		db.Exec("DELETE FROM permissions WHERE path LIKE '/admin/rbac/%' OR path LIKE '/rbac/%'")
		cleanSuperState(t, 1)
	}
	cleanup()
	t.Cleanup(cleanup)

	// 1) 无登记：空转——不取锁（占用态计数桩的 TryLock 未被调用）、不同步、
	//    零写入、零日志
	idle := injectLockStub(t, true)
	logs := captureLogs(t)
	require.NoError(t, SeedDefaults(ctx), "无登记种子应空转不报错")
	assert.False(t, idle.tried, "无登记不得取锁")
	assert.EqualValues(t, 0, takeSeedSnapshot(t, db).menus, "无登记零写入")
	assert.Empty(t, logs.String(), "无登记零日志")

	// 管理端路由登记（权限点同步的数据源——与装配期同形）；种子与同步改走
	// 空闲锁桩，不占真实分布式锁
	injectLockStub(t, false)
	registry.ResetForTest()
	t.Cleanup(registry.ResetForTest)
	registry.RegisterRoutes(registry.PortAdmin, adminapi.Register)

	// 2) 登记两份种子：同步 + 两棵菜单树一次落库（聚合基线）+ 预置角色落库
	RegisterDefaultSeed(sampleSeed("seed-defaults-role"))
	RegisterDefaultSeed(secondSeed())
	logs.Reset()
	require.NoError(t, SeedDefaults(ctx))
	var menus []model.Menu
	require.NoError(t, db.Order("id asc").Find(&menus).Error)
	require.Len(t, menus, 4, "两份种子的菜单树须一并落库（聚合基线一次建线）")
	byTitle := map[string]model.Menu{}
	for _, m := range menus {
		byTitle[m.Title] = m
	}
	entry := syncedPermission(t, db, "GET", "/rbac/roles")
	menuList := syncedPermission(t, db, "GET", "/rbac/menus")
	root, page := byTitle["seed-defaults-root"], byTitle["seed-defaults-page"]
	assert.Equal(t, root.ID, page.ParentID, "第一棵树：页面挂在目录下")
	assert.Equal(t, entry.ID, page.PermissionID, "第一棵树：页面入口经解析落值")
	rootB, pageB := byTitle["seed-defaults-root-b"], byTitle["seed-defaults-page-b"]
	assert.EqualValues(t, 0, rootB.ParentID, "第二棵树：根独立挂根")
	assert.Equal(t, rootB.ID, pageB.ParentID, "第二棵树：页面挂在目录下")
	assert.Equal(t, menuList.ID, pageB.PermissionID, "第二棵树：页面入口经解析落值")
	assert.NotContains(t, logs.String(), "默认菜单基线未应用", "空表首启建线不得记跳过提示")
	assert.Contains(t, logs.String(), seedRefBogus, "未解析的引用须告警并列出（宿主笔误可诊断）")

	var role model.Role
	require.NoError(t, db.Where("title = ?", "seed-defaults-role").First(&role).Error)
	assert.EqualValues(t, 1, role.State, "预置角色启用态")
	assert.Equal(t, attr.DataScopeSelfDept, role.DataScope)
	save := syncedPermission(t, db, "POST", "/rbac/roles")
	assert.ElementsMatch(t, []uint{entry.ID, save.ID}, seedRolePermissionIDs(t, db, "seed-defaults-role"),
		"绑定 = 两形态归一后的可解析点，未解析引用不计")
	assert.ElementsMatch(t, []uint{menuList.ID}, seedRolePermissionIDs(t, db, "seed-defaults-role-b"),
		"第二份种子的预置角色绑定")
	// 预置角色的菜单绑定：本轮建线出的菜单行即刻可解析（建线先于建角色，path
	// 索引取建线后的一次全量读）；缺行引用告警跳过不阻断
	assert.ElementsMatch(t, []uint{root.ID, page.ID}, seedRoleMenuIDs(t, db, "seed-defaults-role"),
		"菜单绑定 = 可解析的菜单 path 集（本轮建出的行参与解析；缺行引用不计）")
	assert.Empty(t, seedRoleMenuIDs(t, db, "seed-defaults-role-b"), "无菜单引用的预置角色零菜单绑定")
	assert.True(t, logHas(logs, "WARN", "菜单引用未解析"), "缺行的菜单引用须告警")
	assert.Contains(t, logs.String(), seedMenuRefBogus, "缺行的菜单引用须告警并列出（宿主笔误可诊断）")

	// 3) 再跑：幂等零变更；管理员改名/停用/定制标题不被覆盖；基线因菜单表
	//    非空整段跳过须留痕（不静默）——记 Info 提示而非告警：每次重启都发生，
	//    属稳态预期行为
	require.NoError(t, db.Exec("UPDATE menus SET title = ? WHERE id = ?", "renamed-by-admin", page.ID).Error)
	require.NoError(t, db.Model(&model.Role{}).Where("id = ?", role.ID).Update("state", 0).Error)
	require.NoError(t, db.Exec("UPDATE permissions SET title = ? WHERE id = ?", "手工定制", entry.ID).Error)
	before := takeSeedSnapshot(t, db)
	logs.Reset()
	require.NoError(t, SeedDefaults(ctx))
	assert.Equal(t, before, takeSeedSnapshot(t, db), "重启幂等：零变更")
	assert.True(t, logHas(logs, "INFO", "默认菜单基线未应用"), "基线因菜单表非空被跳过须记 Info 提示")
	assert.False(t, logHas(logs, "WARN", "默认菜单基线未应用"), "稳态跳过不得告警")
	var renamed model.Menu
	require.NoError(t, db.Where("id = ?", page.ID).First(&renamed).Error)
	assert.Equal(t, "renamed-by-admin", renamed.Title, "管理员改名的菜单不被覆盖")
	var stayed model.Role
	require.NoError(t, db.Where("id = ?", role.ID).First(&stayed).Error)
	assert.EqualValues(t, 0, stayed.State, "管理员停用的预置角色不被重新启用")
	var titled model.Permission
	require.NoError(t, db.Where("id = ?", entry.ID).First(&titled).Error)
	assert.Equal(t, "手工定制", titled.Title, "同步不覆盖手工定制的权限点标题")

	// 4) 锁被他持：确经取锁（计数桩）但返回 nil 不写库；换空闲锁桩重跑才落库。
	//    新预置角色带菜单引用：菜单表已非空（基线整段跳过），菜单 path 索引取
	//    自既有菜单行——后续版本新增预置角色绑既有菜单的现实路径
	RegisterDefaultSeed(defaultSeedStub{roles: []model.RoleSeed{{
		Title: "seed-defaults-role-c", DataScope: attr.DataScopeAll,
		Menus: []string{seedMenuRefPage, seedMenuRefRoot}, Permissions: []string{seedRefRoleListDir},
	}}})
	busy := injectLockStub(t, true)
	beforeC := takeSeedSnapshot(t, db)
	require.NoError(t, SeedDefaults(ctx), "锁被他持应跳过而非报错")
	assert.True(t, busy.tried, "占用跳过须确经取锁（返回 nil 源自占用而非无登记早退）")
	assert.EqualValues(t, 0, seedRoleCount(t, db, "seed-defaults-role-c"), "锁被他持时不得写库")
	assert.Equal(t, beforeC, takeSeedSnapshot(t, db), "锁被他持零写入")
	injectLockStub(t, false)
	require.NoError(t, SeedDefaults(ctx))
	assert.EqualValues(t, 1, seedRoleCount(t, db, "seed-defaults-role-c"), "空闲锁桩下重跑落库（证明上一步确由锁拦截）")
	assert.ElementsMatch(t, []uint{root.ID, page.ID}, seedRoleMenuIDs(t, db, "seed-defaults-role-c"),
		"菜单表非空（基线跳过）时新建的预置角色按既有菜单行绑定")
	assert.ElementsMatch(t, []uint{entry.ID}, seedRolePermissionIDs(t, db, "seed-defaults-role-c"), "权限点绑定照写")

	// 5) super 保留名的角色种子拒建：先移除 super 行，使「同名已存在即跳过」
	// 规则不再兜底——只有保留名守卫能阻止种子建出带授权的 super 角色
	cleanSuperState(t, 1)
	assert.EqualValues(t, 0, seedRoleCount(t, db, core.RoleSuper), "前置：super 行已移除")
	RegisterDefaultSeed(defaultSeedStub{roles: []model.RoleSeed{{
		Title: core.RoleSuper, DataScope: attr.DataScopeAll, Permissions: []string{seedRefRoleListDir},
	}}})
	require.NoError(t, SeedDefaults(ctx), "super 保留名种子只告警不报错")
	assert.EqualValues(t, 0, seedRoleCount(t, db, core.RoleSuper), "super 角色不得经种子建出（保留名守卫）")
}

// TestFirstBootResolvesPermissionMenusAfterSeeding 首次启动的种子与归属补解析分工：
// 种子钩子内嵌的权限点同步先于菜单建线，同步期归属无从解析（菜单行尚不存在）；
// 归属补解析由登记在种子钩子之后的管理端启动钩子完成——同一轮启动内种子建出的
// 菜单即被归属，且只解析一次（种子钩子自身不补解析）。钩子取自模块真实登记，
// 登记序即执行序。种子互斥经进程内空闲锁桩（不占真实分布式锁——并行跑的包
// 同键互斥会偶发被他持整段跳过）。
func TestFirstBootResolvesPermissionMenusAfterSeeding(t *testing.T) {
	// 种子钩子对样例种子的未解析引用会打 WARN：日志捕获到缓冲（用例输出保持干净）
	logs := captureLogs(t)
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{},
		&model.Menu{}, &model.RoleMenu{}))

	resetDefaultSeeds()
	t.Cleanup(resetDefaultSeeds)
	// 菜单基线以「含软删全表计数」为已初始化判据——硬清空回到首启形态；角色与
	// 绑定按本用例键清理；内嵌同步入库的权限点行（本模块管理端路由，含端口段两
	// 形态）按 API 路径收窄清理——归属补解析改写的 menu_id 随行一并清掉
	cleanup := func() {
		db.Exec("DELETE FROM menus")
		db.Exec("DELETE FROM role_menus WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'seed-defaults-%')")
		db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'seed-defaults-%')")
		db.Exec("DELETE FROM roles WHERE title LIKE 'seed-defaults-%'")
		db.Exec("DELETE FROM permissions WHERE path LIKE '/admin/rbac/%' OR path LIKE '/rbac/%'")
		_ = core.InvalidatePermSet(context.Background())
	}
	cleanup()
	t.Cleanup(cleanup)

	// 真实装配：模块 Register 登记管理端路由与管理端作用域启动钩子
	registry.ResetForTest()
	t.Cleanup(registry.ResetForTest)
	Module.Register()
	hooks := registry.BootHooksScoped(registry.ScopeAdmin)
	seedIdx := -1
	for i, h := range hooks {
		if reflect.ValueOf(h).Pointer() == reflect.ValueOf(SeedDefaults).Pointer() {
			seedIdx = i
			break
		}
	}
	require.NotEqual(t, -1, seedIdx, "种子钩子应登记在管理端作用域")
	require.Greater(t, len(hooks), seedIdx+1, "种子钩子之后应登记归属补解析钩子")

	// 归属解析器：角色路由 → 种子页面。页面入口同为该路由的 GET（入口点归属随
	// 页面、补解析跳过），可被归属的是同路由的 POST 行
	core.SetMenuResolver(func(apiPath string) (string, bool) {
		if apiPath == "/rbac/roles" {
			return "/seed-defaults/page", true
		}
		return "", false
	})
	t.Cleanup(func() { core.SetMenuResolver(nil) })
	RegisterDefaultSeed(sampleSeed("seed-defaults-role"))

	// 种子互斥走进程内空闲锁桩，留存取锁事实供断言
	lk := injectLockStub(t, false)

	// 同一轮启动·种子钩子：菜单建线、页面入口经种子解析落值；权限点归属不补解析
	require.NoError(t, hooks[seedIdx](ctx))
	assert.True(t, lk.tried, "种子钩子经锁桩取锁，不占真实分布式锁")
	assert.True(t, logHas(logs, "WARN", "未解析"), "样例种子自带的未解析引用经缓冲告警留痕（不进用例输出）")
	var page model.Menu
	require.NoError(t, db.Where("title = ?", "seed-defaults-page").First(&page).Error, "首次启动菜单建线")
	entry := syncedPermission(t, db, "GET", "/rbac/roles")
	assert.Equal(t, entry.ID, page.PermissionID, "页面入口经种子解析落值")
	save := syncedPermission(t, db, "POST", "/rbac/roles")
	assert.Nil(t, save.MenuID, "种子钩子不补解析权限点归属（留给紧随其后的补解析钩子）")

	// 同一轮启动·补解析钩子（种子钩子之后登记）：种子建出的菜单即被归属
	for _, h := range hooks[seedIdx+1:] {
		require.NoError(t, h(ctx))
	}
	save = syncedPermission(t, db, "POST", "/rbac/roles")
	require.NotNil(t, save.MenuID, "同一轮启动内经补解析钩子归属")
	assert.Equal(t, page.ID, *save.MenuID)
	entry = syncedPermission(t, db, "GET", "/rbac/roles")
	assert.Nil(t, entry.MenuID, "页面入口点归属随页面，补解析跳过")
}

// TestSeedResolverWarnsMalformedAndIgnoresNonPageEntries 解析器告警口径：无空格
// 的畸形引用（切不出方法与路径）随未解析引用一并列出——宿主笔误可诊断，不再
// 静默丢弃；目录/按钮节点的引用字面量从不被消费（建线只给页面节点落入口），
// 不触发告警。日志捕获到缓冲（用例输出保持干净）。
func TestSeedResolverWarnsMalformedAndIgnoresNonPageEntries(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Permission{}))
	logs := captureLogs(t)

	seeds := []DefaultSeed{defaultSeedStub{
		menus: []model.MenuSeed{{
			Title: "refs-root", Type: attr.MenuTypeDirectory, Permission: "GET /rbac/refs/never-consumed",
			Children: []model.MenuSeed{
				{Title: "refs-page", Type: attr.MenuTypePage, Path: "/refs/page", Permission: "GET /rbac/refs/page-missing"},
			},
		}},
		roles: []model.RoleSeed{{Title: "refs-role", Permissions: []string{"GET/rbac/refs/malformed"}}},
	}}
	r, err := newSeedPermissionResolver(ctx, seeds)
	require.NoError(t, err)
	assert.Empty(t, r.ids, "无一行可解析")

	out := logs.String()
	assert.True(t, logHas(logs, "WARN", "未解析"), "未解析引用须告警")
	assert.Contains(t, out, "GET /rbac/refs/page-missing", "页面的未解析入口列出")
	assert.Contains(t, out, "GET/rbac/refs/malformed", "畸形引用随未解析引用一并列出")
	assert.NotContains(t, out, "never-consumed", "目录节点的引用字面量从不被消费，不触发告警")
}

// TestSeedPermissionRefsCollection 种子权限点引用的收集口径：菜单入口只收页面
// 节点（目录/按钮节点的引用字面量从不被消费——不计入解析与告警）；页面入口与
// 角色引用按归一键去重、保持首次出现序；空引用（页面无入口）不计；无空格的
// 畸形引用单独收齐（去重），供随未解析引用一并告警。
func TestSeedPermissionRefsCollection(t *testing.T) {
	seeds := []DefaultSeed{defaultSeedStub{
		menus: []model.MenuSeed{{
			Title: "refs-root", Type: attr.MenuTypeDirectory, Permission: "GET /rbac/refs/dir-literal",
			Children: []model.MenuSeed{
				{Title: "refs-page", Type: attr.MenuTypePage, Path: "/refs/page", Permission: seedRefRoleListDir},
				{Title: "refs-noentry", Type: attr.MenuTypePage, Path: "/refs/noentry"},
				{Title: "refs-btn", Type: attr.MenuTypeButton, Permission: "GET /rbac/refs/button-literal"},
			},
		}},
		roles: []model.RoleSeed{{Title: "refs-role", Permissions: []string{
			seedRefRoleListDir, "GET/rbac/refs/malformed", seedRefBogus, "GET/rbac/refs/malformed",
		}}},
	}}
	refs, malformed := seedPermissionRefs(seeds)
	assert.Equal(t, []string{seedRefRoleListDir, seedRefBogus}, refs,
		"页面入口与角色引用按首次出现序去重；目录/按钮节点的字面量与空引用不计")
	assert.Equal(t, []string{"GET/rbac/refs/malformed"}, malformed, "无空格的畸形引用单独收齐（去重）")
}

// TestResetDefaultDataForTest 复位三槽：种子切片、标题解析器链、菜单解析器
// ——宿主测试包逐用例重登记前调用的依据；复位后空态可见、幂等无 panic。
func TestResetDefaultDataForTest(t *testing.T) {
	t.Cleanup(ResetDefaultDataForTest)
	RegisterDefaultSeed(defaultSeedStub{})
	RegisterTitleResolver(func(method, path string) (string, bool) { return "t", true })
	RegisterMenuResolver(func(apiPath string) (string, bool) { return "/", true })
	require.NotEmpty(t, registeredDefaultSeeds())
	require.True(t, core.HasMenuResolver())

	ResetDefaultDataForTest()
	require.Empty(t, registeredDefaultSeeds(), "种子切片清空")
	require.False(t, core.HasMenuResolver(), "菜单解析器注销")
	require.False(t, core.HasTitleResolversForTest(), "标题解析器链清空")

	ResetDefaultDataForTest() // 幂等、无 panic
}
