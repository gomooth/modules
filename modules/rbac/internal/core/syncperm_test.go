package core

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/locker"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
)

// TestSyncPermissions 路由权限点同步命令（扫 gin 路由表
// 增量 upsert——不删既有、不动绑定；幂等）。
func TestSyncPermissions(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{},
		&model.RbacUserPermission{}))

	cleanup := func() {
		db.Exec("DELETE FROM role_permissions WHERE permission_id IN (SELECT id FROM permissions WHERE path LIKE '/sync-test/%')")
		db.Exec("DELETE FROM permissions WHERE path LIKE '/sync-test/%'")
	}
	cleanup()
	t.Cleanup(cleanup)
	t.Cleanup(registry.ResetForTest)

	// scratch 路由集：两类路由 + 一条权限点不覆盖的
	scratchRegister := func(r *gin.Engine) {
		r.GET("/sync-test/alpha", func(c *gin.Context) {})
		r.POST("/sync-test/beta/:id", func(c *gin.Context) {})
	}

	// 首次同步：建 2 条 API 权限点（注册形态 path）
	stats, err := SyncPermissions(ctx, scratchRegister)
	require.NoError(t, err)
	assert.Equal(t, 2, stats.Created, "首次同步应建 2 条权限点")

	var perms []model.Permission
	require.NoError(t, db.Where("path LIKE ?", "/sync-test/%").Find(&perms).Error)
	assert.Len(t, perms, 2)
	byPath := map[string]model.Permission{}
	for _, p := range perms {
		byPath[p.Path] = p
		assert.Equal(t, attr.PermissionTypeAPI, p.Type)
		assert.Equal(t, int8(1), p.State)
	}
	assert.Equal(t, "GET", byPath["/sync-test/alpha"].Method)
	assert.Equal(t, "POST", byPath["/sync-test/beta/:id"].Method, "参数路由存注册形态")
	assert.Nil(t, byPath["/sync-test/alpha"].MenuID, "未注入解析器时新建行归属保持未解析")

	// 手工改 title（既有定制保护验证）
	require.NoError(t, db.Model(&model.Permission{}).
		Where("path = ?", "/sync-test/alpha").Update("title", "定制名").Error)

	// 重复同步：零新增、不覆盖 title、不删
	stats, err = SyncPermissions(ctx, scratchRegister)
	require.NoError(t, err)
	assert.Equal(t, 0, stats.Created, "重复同步零新增")

	var alpha model.Permission
	require.NoError(t, db.Where("path = ?", "/sync-test/alpha").First(&alpha).Error)
	assert.Equal(t, "定制名", alpha.Title, "重复同步不覆盖既有定制")

	// 路由缩减（beta 消失）：既有权限点保留（不删语义）
	stats, err = SyncPermissions(ctx, func(r *gin.Engine) {
		r.GET("/sync-test/alpha", func(c *gin.Context) {})
	})
	require.NoError(t, err)
	assert.Equal(t, 0, stats.Created)
	var cnt int64
	require.NoError(t, db.Model(&model.Permission{}).Where("path LIKE ?", "/sync-test/%").Count(&cnt).Error)
	assert.Equal(t, int64(2), cnt, "路由缩减后既有权限点不删（绑定侧自决清理）")

	// 新路由出现：增量 1
	stats, err = SyncPermissions(ctx, func(r *gin.Engine) {
		r.GET("/sync-test/alpha", func(c *gin.Context) {})
		r.POST("/sync-test/beta/:id", func(c *gin.Context) {})
		r.DELETE("/sync-test/gamma", func(c *gin.Context) {})
	})
	require.NoError(t, err)
	assert.Equal(t, 1, stats.Created, "新路由增量 1")
}

// stubPermDAO 只覆写关注方法的 DAO 桩（其余方法不触达）。
type stubPermDAO struct {
	dao.IPermission
	firstErr     error
	createCalled int
}

func (s *stubPermDAO) FirstByAPIPoint(ctx context.Context, method, path string) (*model.Permission, error) {
	return nil, s.firstErr
}

func (s *stubPermDAO) Create(ctx context.Context, p *model.Permission) error {
	s.createCalled++
	return nil
}

func (s *stubPermDAO) ConvergeDuplicateAPIPoints(ctx context.Context) (int64, int64, error) {
	return 0, 0, nil
}

func (s *stubPermDAO) ListAPIPoints(ctx context.Context) ([]model.Permission, error) {
	return nil, nil
}

// TestSyncPermissionsReadErrorAborts 读错误中止：定位查询的非 NotFound 错误
// 必须原样上抛并中止同步——吞错当「不存在」会把网络抖动放大成整表重复新建。
func TestSyncPermissionsReadErrorAborts(t *testing.T) {
	stub := &stubPermDAO{firstErr: assert.AnError}
	orig := newPermDAO
	newPermDAO = func() dao.IPermission { return stub }
	t.Cleanup(func() { newPermDAO = orig })

	stats, err := SyncPermissions(context.Background(), func(r *gin.Engine) {
		r.GET("/sync-test/read-err", func(c *gin.Context) {})
	})
	assert.Error(t, err, "读错误应中止同步")
	assert.Equal(t, 0, stub.createCalled, "读错误时不得新建权限点")
	assert.Equal(t, 0, stats.Created)
}

// TestSyncPermissionsConvergeLegacy 存量重复行收敛（同步入口语义）：
// 预置同点 3 行、绑定落在较大 id 上；同步后只剩最小 id 行、绑定全在
// 保留行上、输出含收敛与迁移计数——绑在较大 id 上的角色不静默失去权限点。
func TestSyncPermissionsConvergeLegacy(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserPermission{}))

	const path = "/sync-test/legacy-dup"
	cleanup := func() {
		db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'sync-conv-%')")
		db.Exec("DELETE FROM permissions WHERE path = ?", path)
		db.Exec("DELETE FROM roles WHERE title LIKE 'sync-conv-%'")
	}
	cleanup()
	t.Cleanup(cleanup)

	ids := make([]uint, 0, 3)
	for i := 0; i < 3; i++ {
		p := &model.Permission{Type: attr.PermissionTypeAPI, Title: "dup", Method: "GET", Path: path, State: 1}
		require.NoError(t, db.Create(p).Error)
		ids = append(ids, p.ID)
	}
	keep, extraA, extraB := ids[0], ids[1], ids[2]

	roleA := &model.Role{Title: "sync-conv-a", State: 1}
	roleB := &model.Role{Title: "sync-conv-b", State: 1}
	require.NoError(t, db.Create(roleA).Error)
	require.NoError(t, db.Create(roleB).Error)
	require.NoError(t, db.Create(&model.RolePermission{RoleID: roleA.ID, PermissionID: extraA}).Error)
	require.NoError(t, db.Create(&model.RolePermission{RoleID: roleB.ID, PermissionID: extraB}).Error)

	stats, err := SyncPermissions(ctx, func(r *gin.Engine) {
		r.GET(path, func(c *gin.Context) {})
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), stats.Merged, "收敛多余行 2 行")
	assert.Equal(t, int64(2), stats.MovedBindings, "迁移绑定 2 条")

	var alive []model.Permission
	require.NoError(t, db.Where("path = ? AND deleted_at IS NULL", path).Find(&alive).Error)
	require.Len(t, alive, 1)
	assert.Equal(t, keep, alive[0].ID, "只保留最小 id 行")

	var binds []model.RolePermission
	require.NoError(t, db.Where("role_id IN ? AND deleted_at IS NULL", []uint{roleA.ID, roleB.ID}).Find(&binds).Error)
	require.Len(t, binds, 2)
	for _, b := range binds {
		assert.Equal(t, keep, b.PermissionID, "绑定应全在保留行上（角色权限不丢）")
	}
}

// TestSyncPermissionsConcurrent 并发同步同一新路由只落一行：8 执行者同进程
// 并发调用，同步入口互斥使其串行——无互斥时 check-then-create 竞态落多行。
func TestSyncPermissionsConcurrent(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Permission{}, &model.RbacUserPermission{}))

	const path = "/sync-test/conc"
	cleanup := func() {
		db.Exec("DELETE FROM permissions WHERE path = ?", path)
	}
	cleanup()
	t.Cleanup(cleanup)

	mount := func(r *gin.Engine) {
		r.GET(path, func(c *gin.Context) {})
	}

	const workers = 8
	errs := make([]error, workers)
	var wg sync.WaitGroup
	gate := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-gate // 起跑闸：8 执行者对齐后同时发起，最大化竞态窗口
			_, errs[i] = SyncPermissions(ctx, mount)
		}(i)
	}
	close(gate)
	wg.Wait()
	for i, err := range errs {
		// 互斥下两种合法终态：拿到锁执行成功；锁被他持报错退出
		// （跨进程分布式锁语义，同进程并发同样成立）
		assert.True(t, err == nil || errors.Is(err, ErrSyncOccupied), "worker %d err=%v", i, err)
	}

	var cnt int64
	require.NoError(t, db.Model(&model.Permission{}).Where("path = ? AND deleted_at IS NULL", path).Count(&cnt).Error)
	assert.Equal(t, int64(1), cnt, "并发同步同一路由应只落一行")
}

// occupiedLocker 恒被他持的锁桩。
type occupiedLocker struct {
	locker.ILocker
}

func (occupiedLocker) TryLock(ctx context.Context, key string) error {
	return locker.ErrLockOccupied
}

// TestSyncPermissionsLockOccupied 互斥锁被他持（另一实例同步进行中）：
// 本轮报错退出，不得并发写入。
func TestSyncPermissionsLockOccupied(t *testing.T) {
	orig := syncLockerFn
	syncLockerFn = func() (locker.ILocker, error) { return occupiedLocker{}, nil }
	t.Cleanup(func() { syncLockerFn = orig })

	_, err := SyncPermissions(context.Background(), func(r *gin.Engine) {
		r.GET("/sync-test/locked", func(c *gin.Context) {})
	})
	assert.ErrorIs(t, err, ErrSyncOccupied, "锁被他持应报错退出")
}

// TestSyncTitleResolver 标题解析器：未注入时新建行标题保持出厂形态
// 「METHOD 注册形态path」；注入后新建行用解析标题、既有行仍为出厂形态时回填
// 并计入 Updated；手改过的标题不覆盖；选项覆盖优先于包级登记。
func TestSyncTitleResolver(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Permission{}))

	cleanup := func() {
		db.Exec("DELETE FROM permissions WHERE path IN ('/admin/x', '/admin/y', '/admin/z')")
	}
	cleanup()
	t.Cleanup(cleanup)
	t.Cleanup(resetTitleResolvers)

	permByPath := func(path string) model.Permission {
		var p model.Permission
		require.NoError(t, db.Where("path = ?", path).First(&p).Error)
		return p
	}

	// 未注入：新建行标题 = 出厂形态
	_, err := SyncPermissions(ctx, func(r *gin.Engine) {
		r.GET("/admin/x", func(c *gin.Context) {})
	})
	require.NoError(t, err)
	assert.Equal(t, "GET /admin/x", permByPath("/admin/x").Title, "未注入解析器应保持出厂形态标题")

	// 注入（包级登记）：既有行仍为出厂形态 → 回填并计入 Updated
	AddTitleResolver(func(method, path string) (string, bool) {
		switch path {
		case "/admin/x":
			return "标题甲", true
		case "/admin/y", "/admin/z":
			return "标题乙", true
		}
		return "", false
	})
	stats, err := SyncPermissions(ctx, func(r *gin.Engine) {
		r.GET("/admin/x", func(c *gin.Context) {})
	})
	require.NoError(t, err)
	assert.Equal(t, 1, stats.Updated, "出厂形态标题应被回填并计入 Updated")
	assert.Equal(t, "标题甲", permByPath("/admin/x").Title)

	// 手改过的标题不覆盖
	require.NoError(t, db.Model(&model.Permission{}).Where("path = ?", "/admin/x").Update("title", "手改名").Error)
	stats, err = SyncPermissions(ctx, func(r *gin.Engine) {
		r.GET("/admin/x", func(c *gin.Context) {})
	})
	require.NoError(t, err)
	assert.Equal(t, 0, stats.Updated, "手改标题不得覆盖")
	assert.Equal(t, "手改名", permByPath("/admin/x").Title)

	// 选项覆盖优先于包级登记：登记解析器命中 /admin/y，选项解析器恒不命中
	// → 新建行仍走出厂形态（用例内覆盖生效）
	stats, err = SyncPermissions(ctx, func(r *gin.Engine) {
		r.GET("/admin/x", func(c *gin.Context) {})
		r.GET("/admin/y", func(c *gin.Context) {})
	}, WithTitleResolver(func(string, string) (string, bool) { return "", false }))
	require.NoError(t, err)
	assert.Equal(t, 1, stats.Created, "新路由增量 1")
	assert.Equal(t, "GET /admin/y", permByPath("/admin/y").Title, "选项覆盖应优先于包级登记")

	// 未传选项：登记值生效——新行用解析标题、既有出厂形态行回填、手改名不动
	stats, err = SyncPermissions(ctx, func(r *gin.Engine) {
		r.GET("/admin/x", func(c *gin.Context) {})
		r.GET("/admin/y", func(c *gin.Context) {})
		r.GET("/admin/z", func(c *gin.Context) {})
	})
	require.NoError(t, err)
	assert.Equal(t, 1, stats.Created, "新路由增量 1")
	assert.Equal(t, "标题乙", permByPath("/admin/z").Title, "未传选项应取登记解析标题")
	assert.Equal(t, 1, stats.Updated, "出厂形态行应回填且手改名行不计入")
	assert.Equal(t, "标题乙", permByPath("/admin/y").Title)
	assert.Equal(t, "手改名", permByPath("/admin/x").Title)
}

// resetTitleResolvers 测试复位包级标题解析器登记（仅测试调用；清空登记序）。
func resetTitleResolvers() {
	titleResolverMu.Lock()
	defer titleResolverMu.Unlock()
	titleResolvers = nil
}

// errLockUnreachable 锁桩返回的基础设施故障。
var errLockUnreachable = errors.New("locker unreachable")

// failedLocker 恒故障的锁桩（模拟 locker 基础设施不可达）。
type failedLocker struct {
	locker.ILocker
}

func (failedLocker) TryLock(ctx context.Context, key string) error {
	return errLockUnreachable
}

// TestSyncPermissionsLockFailure 基础设施故障与锁被他持区分：前者原样上抛，
// 不得映射成「同步已在执行中」误导排障方向。
func TestSyncPermissionsLockFailure(t *testing.T) {
	orig := syncLockerFn
	syncLockerFn = func() (locker.ILocker, error) { return failedLocker{}, nil }
	t.Cleanup(func() { syncLockerFn = orig })

	_, err := SyncPermissions(context.Background(), func(r *gin.Engine) {
		r.GET("/sync-test/lock-failure", func(c *gin.Context) {})
	})
	require.Error(t, err)
	assert.False(t, errors.Is(err, ErrSyncOccupied), "基础设施故障不得报成同步已占用")
	assert.True(t, errors.Is(err, errLockUnreachable), "故障应原样上抛，got %v", err)
}

// TestResetTitleResolvers 复位清空包级标题解析器链（幂等）——宿主测试
// 包逐用例重登记前调用的依据。
func TestResetTitleResolvers(t *testing.T) {
	t.Cleanup(ResetTitleResolvers) // 中途失败不得把「t」解析器泄漏进后续用例
	AddTitleResolver(func(method, path string) (string, bool) { return "t", true })
	require.True(t, HasTitleResolversForTest(), "登记后应有解析器")
	ResetTitleResolvers()
	_, ok := registeredTitleResolver("GET", "/x")
	require.False(t, ok, "复位后零命中")
	require.False(t, HasTitleResolversForTest())
	ResetTitleResolvers() // 幂等
}

// TestRouteFilterRegistration 路由过滤器登记位：nil 忽略、登记后任一命中即
// 排除、复位清空（幂等）——宿主测试包逐用例重登记前调用的依据。
func TestRouteFilterRegistration(t *testing.T) {
	t.Cleanup(ResetRouteFilters) // 中途失败不得把用例过滤器泄漏进后续用例
	require.False(t, HasRouteFiltersForTest(), "初始空态")
	require.False(t, registeredRouteFilter("GET", "/x"))

	AddRouteFilter(nil) // nil 忽略不计
	require.False(t, HasRouteFiltersForTest(), "nil 登记不得入链")

	AddRouteFilter(func(method, path string) bool { return path == "/noise" })
	require.True(t, HasRouteFiltersForTest(), "登记后应有过滤器")
	require.True(t, registeredRouteFilter("GET", "/noise"), "命中的路由应被排除")
	require.False(t, registeredRouteFilter("GET", "/keep"), "未命中的路由不排除")

	ResetRouteFilters()
	require.False(t, HasRouteFiltersForTest())
	require.False(t, registeredRouteFilter("GET", "/noise"), "复位后零命中")
	ResetRouteFilters() // 幂等
}

// TestSyncPermissionsRouteFilter 路由过滤语义：被过滤路由不入权限点（跳过建行）；
// 存量行退役（不分启停）——角色绑定与用户直授清掉、页面入口引用解引用置 0、
// 行软删；重跑幂等零重复；选项覆盖优先于包级登记（登记被忽略后同一路由可
// 再建行，下次走登记值同步再退役）。
func TestSyncPermissionsRouteFilter(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{},
		&model.RbacUserPermission{}, &model.Menu{}))

	const keepPath = "/sync-rf/keep"
	const noisePath = "/sync-rf/noise"
	cleanup := func() {
		db.Exec("DELETE FROM role_permissions WHERE permission_id IN (SELECT id FROM permissions WHERE path LIKE '/sync-rf/%')")
		db.Exec("DELETE FROM rbac_user_permissions WHERE permission_id IN (SELECT id FROM permissions WHERE path LIKE '/sync-rf/%')")
		db.Exec("DELETE FROM menus WHERE path LIKE '/sync-rf-menu%'")
		db.Exec("DELETE FROM permissions WHERE path LIKE '/sync-rf/%'")
	}
	cleanup()
	t.Cleanup(cleanup)
	t.Cleanup(ResetRouteFilters)

	// 存量启用行 + 角色/用户绑定 + 页面入口引用（退役处置的完整输入）
	noise := &model.Permission{Type: attr.PermissionTypeAPI, Title: "noise", Method: "GET", Path: noisePath, State: 1}
	require.NoError(t, db.Create(noise).Error)
	role := &model.Role{Title: "sync-rf-role", State: 1}
	require.NoError(t, db.Create(role).Error)
	require.NoError(t, db.Create(&model.RolePermission{RoleID: role.ID, PermissionID: noise.ID}).Error)
	require.NoError(t, db.Create(&model.RbacUserPermission{UserID: 42, PermissionID: noise.ID}).Error)
	entry := &model.Menu{ParentID: 0, Title: "sync-rf-entry", Type: attr.MenuTypePage, Path: "/sync-rf-menu",
		PermissionID: noise.ID, Sort: 1, State: 1}
	require.NoError(t, db.Create(entry).Error)

	// 包级登记：noise 被过滤、keep 保留
	AddRouteFilter(func(method, path string) bool { return path == noisePath })

	mount := func(r *gin.Engine) {
		r.GET(keepPath, func(c *gin.Context) {})
		r.GET(noisePath, func(c *gin.Context) {})
		r.GET("/sync-rf/ping", func(c *gin.Context) {}) // 命中内置模块探活形态
	}

	// 首次同步：keep 建 1 行；noise 不建行且存量行退役（绑定清掉、入口解引用）
	stats, err := SyncPermissions(ctx, mount)
	require.NoError(t, err)
	assert.Equal(t, 1, stats.Created, "仅未过滤路由建行")
	assert.Equal(t, int64(1), stats.Retired, "存量启用行应退役")
	assert.Equal(t, int64(2), stats.RetiredBindings, "角色绑定与用户直授应清掉")

	var liveNoise int64
	require.NoError(t, db.Model(&model.Permission{}).Where("path = ? AND deleted_at IS NULL", noisePath).Count(&liveNoise).Error)
	assert.Equal(t, int64(0), liveNoise, "被过滤路由不得有活权限点行")

	var roleBind, userBind int64
	require.NoError(t, db.Model(&model.RolePermission{}).Where("role_id = ? AND deleted_at IS NULL", role.ID).Count(&roleBind).Error)
	require.NoError(t, db.Model(&model.RbacUserPermission{}).Where("user_id = ? AND deleted_at IS NULL", 42).Count(&userBind).Error)
	assert.Equal(t, int64(0), roleBind, "角色绑定应清掉（软删）")
	assert.Equal(t, int64(0), userBind, "用户直授应清掉（软删）")

	var gotEntry model.Menu
	require.NoError(t, db.Where("path = ?", "/sync-rf-menu").First(&gotEntry).Error)
	assert.Equal(t, uint(0), gotEntry.PermissionID, "页面入口引用应解引用置 0")

	var keep model.Permission
	require.NoError(t, db.Where("path = ?", keepPath).First(&keep).Error)
	assert.False(t, keep.DeletedAt.Valid, "未过滤路由的既有行不受影响")

	// 重跑幂等：零新建、零退役、零清绑
	stats, err = SyncPermissions(ctx, mount)
	require.NoError(t, err)
	assert.Equal(t, 0, stats.Created)
	assert.Equal(t, int64(0), stats.Retired, "已退役行不得重复退役")
	assert.Equal(t, int64(0), stats.RetiredBindings)

	// 选项覆盖优先于包级登记：选项过滤器不排除 noise → 登记值被忽略，
	// 软删的 noise 行按「不存在」再建（此时它是普通路由）
	stats, err = SyncPermissions(ctx, mount, WithRouteFilter(func(method, path string) bool {
		return path == "/sync-rf/other"
	}))
	require.NoError(t, err)
	assert.Equal(t, 1, stats.Created, "选项覆盖后 noise 应按未过滤路由再建行")
	assert.Equal(t, int64(0), stats.Retired, "选项过滤器不命中 noise 不得退役")

	// 内置层不受宿主层覆盖影响：模块探活形态路由（宿主选项未登记）仍排除不建行
	var echoPing int64
	require.NoError(t, db.Model(&model.Permission{}).Where("path = ? AND deleted_at IS NULL", "/sync-rf/ping").Count(&echoPing).Error)
	assert.Zero(t, echoPing, "宿主层被选项覆盖不影响内置层（模块探活形态仍排除）")

	// 未传选项：登记值重新生效——再建的 noise 行再次退役
	stats, err = SyncPermissions(ctx, mount)
	require.NoError(t, err)
	assert.Equal(t, int64(1), stats.Retired, "登记值生效应再退役 noise")
	assert.Equal(t, int64(0), stats.RetiredBindings, "上次退役已清绑定，本次无绑定可清")
	require.NoError(t, db.Model(&model.Permission{}).Where("path = ? AND deleted_at IS NULL", noisePath).Count(&liveNoise).Error)
	assert.Equal(t, int64(0), liveNoise, "noise 行应保持退役")
}
