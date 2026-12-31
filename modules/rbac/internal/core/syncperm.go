package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/locker"

	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
)

// ErrSyncOccupied 同步互斥锁被他持（另一实例同步进行中）。
var ErrSyncOccupied = errors.New("rbac permission sync is already running")

// syncLockKey 同步互斥锁键（跨进程互斥粒度=同步命令本体）。
const syncLockKey = "rbac:sync-permissions"

// procSyncMu locker 未启用时的进程内兜底互斥（单进程多 goroutine 并发同步）。
var procSyncMu sync.Mutex

// syncLockerFn 同步互斥锁实例注入缝（缺省 global.Locker；测试注入桩）。
var syncLockerFn = global.Locker

// SetSyncLockerForTest 注入同步互斥锁工厂桩（测试专用：跨包用例驱动锁被他持
// 语义；nil 恢复缺省 global.Locker。生产禁止调用）。
func SetSyncLockerForTest(fn func() (locker.ILocker, error)) {
	if fn == nil {
		syncLockerFn = global.Locker
		return
	}
	syncLockerFn = fn
}

// newPermDAO 权限点 DAO 注入缝（缺省 dao.NewPermission；测试注入桩）。
var newPermDAO = dao.NewPermission

// SyncStats 同步命令统计。
type SyncStats struct {
	Created         int   // 新建权限点数
	Updated         int   // 标题回填数（出厂形态标题被解析器刷新的既有行数）
	Exists          int   // 既有命中数（标题仍为出厂形态时可能被回填）
	Merged          int64 // 存量重复权限点收敛行数
	MovedBindings   int64 // 收敛时迁移到保留行的角色绑定与用户直授数
	Retired         int64 // 被路由过滤退役的存量权限点行数
	RetiredBindings int64 // 退役时清掉的角色绑定与用户直授数
}

// TitleResolver 权限点标题解析器：入参为（HTTP 方法, 注册形态 path），返回
// 显示标题与是否命中；登记多个时按登记序首个命中（标题表属宿主，市场不内置
// ——缺省标题恒为出厂形态「METHOD PATH」，语言中立）。
type TitleResolver func(method, path string) (title string, ok bool)

// 包级登记的标题解析器（根包 RegisterTitleResolver 调用位；SyncPermissions
// 未传对应选项时按登记序首个命中）。登记发生在装配期、读取在同步期，
// 互斥保读写隔离。
var (
	titleResolverMu sync.RWMutex
	titleResolvers  []TitleResolver
)

// AddTitleResolver 追加登记包级标题解析器（按登记序首个命中）。
func AddTitleResolver(r TitleResolver) {
	titleResolverMu.Lock()
	defer titleResolverMu.Unlock()
	titleResolvers = append(titleResolvers, r)
}

// ResetTitleResolvers 清空包级标题解析器链（无生产调用方：供根包
// ResetDefaultDataForTest 组合复位与测试逐用例重登记前调用）。
func ResetTitleResolvers() {
	titleResolverMu.Lock()
	defer titleResolverMu.Unlock()
	titleResolvers = nil
}

// HasTitleResolversForTest 是否有已登记的标题解析器（测试断言空态用）。
func HasTitleResolversForTest() bool {
	titleResolverMu.RLock()
	defer titleResolverMu.RUnlock()
	return len(titleResolvers) > 0
}

// registeredTitleResolver 登记序首个命中的标题（无命中返回空串）。
func registeredTitleResolver(method, path string) (string, bool) {
	titleResolverMu.RLock()
	defer titleResolverMu.RUnlock()
	for _, r := range titleResolvers {
		if title, ok := r(method, path); ok && title != "" {
			return title, true
		}
	}
	return "", false
}

// RouteFilter 权限点路由过滤器：入参为（HTTP 方法, 注册形态 path——目录隔离
// 形态含端口段），返回 true 表示该路由不是权限点——同步跳过建行，存量行退役。
// 过滤表属宿主（框架探活/匿名与本人自助路由等根本不该进授权树的路由），市场
// 不内置；登记多个时任一命中即排除。
type RouteFilter func(method, path string) bool

// 包级登记的路由过滤器（根包 RegisterRouteFilter 调用位；SyncPermissions 未传
// 对应选项时取登记值）。登记发生在装配期、读取在同步期，互斥保读写隔离。
var (
	routeFilterMu sync.RWMutex
	routeFilters  []RouteFilter
)

// AddRouteFilter 追加登记包级路由过滤器（任一命中即排除）。
func AddRouteFilter(r RouteFilter) {
	if r == nil {
		return
	}
	routeFilterMu.Lock()
	defer routeFilterMu.Unlock()
	routeFilters = append(routeFilters, r)
}

// ResetRouteFilters 清空包级路由过滤器链（无生产调用方：供根包
// ResetDefaultDataForTest 组合复位与测试逐用例重登记前调用）。
func ResetRouteFilters() {
	routeFilterMu.Lock()
	defer routeFilterMu.Unlock()
	routeFilters = nil
}

// HasRouteFiltersForTest 是否有已登记的路由过滤器（测试断言空态用）。
func HasRouteFiltersForTest() bool {
	routeFilterMu.RLock()
	defer routeFilterMu.RUnlock()
	return len(routeFilters) > 0
}

// hasRegisteredRouteFilters 是否登记过路由过滤器（同步零开销门控：未登记时
// 不做全表读的退役匹配）。
func hasRegisteredRouteFilters() bool {
	routeFilterMu.RLock()
	defer routeFilterMu.RUnlock()
	return len(routeFilters) > 0
}

// registeredRouteFilter 任一登记过滤器命中即排除。
func registeredRouteFilter(method, path string) bool {
	routeFilterMu.RLock()
	defer routeFilterMu.RUnlock()
	for _, f := range routeFilters {
		if f(method, path) {
			return true
		}
	}
	return false
}

// syncOptions 同步选项（With 系列注入；未传的字段取包级登记值）。
type syncOptions struct {
	menuResolver  MenuResolver
	titleResolver TitleResolver
	routeFilter   RouteFilter
}

// SyncOption 同步选项注入（用例内覆盖包级登记值）。
type SyncOption func(*syncOptions)

// WithMenuResolver 覆盖归属菜单解析器（未传时取 SetMenuResolver 登记值）。
func WithMenuResolver(r MenuResolver) SyncOption {
	return func(o *syncOptions) { o.menuResolver = r }
}

// WithRouteFilter 覆盖路由过滤器（未传时取 AddRouteFilter 登记值——任一命中
// 即排除；显式传 nil 不可能有此形态：nil 与未传不可区分，复位走 Reset）。
func WithRouteFilter(r RouteFilter) SyncOption {
	return func(o *syncOptions) { o.routeFilter = r }
}

// WithTitleResolver 覆盖标题解析器（未传时取 AddTitleResolver 登记值——
// 登记序首个命中）。
func WithTitleResolver(r TitleResolver) SyncOption {
	return func(o *syncOptions) { o.titleResolver = r }
}

// defaultTitle 出厂标题形态（语言中立缺省：「METHOD 注册形态path」）。
func defaultTitle(method, path string) string {
	return fmt.Sprintf("%s %s", method, path)
}

// resolveTitle 同步标题解析：解析器注入且命中用解析标题，否则出厂形态。
func resolveTitle(r TitleResolver, method, path string) string {
	if r != nil {
		if title, ok := r(method, path); ok && title != "" {
			return title
		}
	}
	return defaultTitle(method, path)
}

// SyncPermissions 路由权限点同步（命令 rbac:sync-permissions 的实现体）：
// 以 scratch gin 引擎挂载全部管理端路由（调用方传挂载闭包），遍历路由表
// 的（method, 注册形态 path）对 permissions 表做增量 upsert——
//   - 不存在 → 建（type=API、state=1、title=method+path 缺省；注入了归属
//     解析器时按解析结果写入 menu_id，命中不到菜单行静默落 NULL；注入了
//     标题解析器且命中时用解析标题）
//   - 已存在 → 不动（含手工定制 title/启停）；仅当标题仍为出厂形态且标题
//     解析器命中时回填（统计 Updated——手工定制绝不覆盖）
//   - 路由消失 → 既有权限点保留（绑定侧自决清理）
//   - 路由被过滤器排除（宿主登记了 RouteFilter）→ 不入权限点：跳过建行，
//     且存量行退役（清绑定、解引用页面入口、软删——统计 Retired）
//
// 同步开始前对存量重复权限点做收敛（同 (method, path, type) 保留最小 id，
// 角色绑定、用户直授与页面入口引用先迁移后软删，统计计入 Merged/MovedBindings
// ——页面入口改指不计入 MovedBindings）；登记了路由过滤器时再做存量退役
// （先于增量 upsert：被过滤路由的既有行软删后不再参与后续 upsert，幂等重跑
// 零重复）；全程持同步互斥锁（locker 未启用降级进程内互斥并告警；锁被他持
// 报 ErrSyncOccupied 退出）。尾部统一失效权限集缓存。
func SyncPermissions(ctx context.Context, mount func(*gin.Engine), opts ...SyncOption) (*SyncStats, error) {
	options := syncOptions{}
	for _, opt := range opts {
		opt(&options)
	}
	resolver := options.menuResolver
	if resolver == nil {
		resolver = registeredMenuResolver()
	}
	titleResolver := options.titleResolver
	if titleResolver == nil {
		titleResolver = registeredTitleResolver
	}
	// 路由过滤器：未传选项取登记值；全未登记保持 nil——建行跳过与存量退役
	// 两处都按 nil 门控，市场缺省（宿主未登记）零额外查询
	routeFilter := options.routeFilter
	if routeFilter == nil && hasRegisteredRouteFilters() {
		routeFilter = registeredRouteFilter
	}

	release, err := acquireSyncLock(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	gin.SetMode(gin.TestMode)
	router := gin.New()
	mount(router)

	stats := &SyncStats{}
	permDAO := newPermDAO()

	// 存量重复行收敛（先于增量 upsert：新建前先清场，保证本次同步本身
	// 不再产出重复）
	stats.Merged, stats.MovedBindings, err = permDAO.ConvergeDuplicateAPIPoints(ctx)
	if err != nil {
		return stats, err
	}

	// 存量被过滤点退役（先于增量 upsert：软删后不再参与后续 upsert）。全量
	// 读活行在宿主侧匹配——过滤语义属宿主、按行判定比按路由表判定覆盖更全
	// （含路由已消失的遗留行）
	if routeFilter != nil {
		rows, rerr := permDAO.ListAPIPoints(ctx)
		if rerr != nil {
			return stats, rerr
		}
		retireIDs := make([]uint, 0, len(rows))
		for _, row := range rows {
			if routeFilter(row.Method, row.Path) {
				retireIDs = append(retireIDs, row.ID)
			}
		}
		if len(retireIDs) > 0 {
			retired, cleared, rerr := permDAO.RetireAPIPoints(ctx, retireIDs)
			if rerr != nil {
				return stats, rerr
			}
			stats.Retired = retired
			stats.RetiredBindings = cleared
		}
	}

	// 归属索引仅在注入解析器时加载（市场缺省不解析归属，零额外查询）
	var idx menuIndex
	if resolver != nil {
		var menus []model.Menu
		menus, err = dao.NewMenu().AllIncludeDisabled(ctx)
		if err != nil {
			return stats, err
		}
		idx = buildMenuIndex(menus)
	}

	for _, r := range router.Routes() {
		// 被过滤路由不入权限点：跳过建行（存量行已在上面的退役段软删，
		// 软删行经 gorm 作用域不再被 FirstByAPIPoint 命中，不会复活）
		if routeFilter != nil && routeFilter(r.Method, r.Path) {
			continue
		}
		existing, err := permDAO.FirstByAPIPoint(ctx, r.Method, r.Path)
		if err != nil {
			// 读错误（非 NotFound）中止：吞错当「不存在」会把连接抖动
			// 放大成整表重复新建
			return stats, err
		}
		if existing != nil {
			stats.Exists++
			// 标题回填：仅出厂形态标题可被解析器刷新（手工定制与既有解析
			// 结果绝不覆盖——管理员改名是权威）
			if existing.Title == defaultTitle(r.Method, r.Path) {
				title, ok := titleResolver(r.Method, r.Path)
				if ok && title != "" && title != existing.Title {
					if err := permDAO.Update(ctx, existing.ID, &model.Permission{Title: title}, "title"); err != nil {
						return stats, err
					}
					stats.Updated++
				}
			}
			continue
		}

		if err := permDAO.Create(ctx, &model.Permission{
			Type:   attr.PermissionTypeAPI,
			Title:  resolveTitle(titleResolver, r.Method, r.Path),
			Method: r.Method,
			Path:   r.Path,
			State:  1,
			MenuID: resolveMenuID(idx, resolver, AdminAPIPath(r.Path)),
		}); err != nil {
			return stats, err
		}
		stats.Created++
	}

	if err := InvalidatePermSet(ctx); err != nil {
		return stats, err
	}
	return stats, nil
}

// acquireSyncLock 同步互斥锁获取：locker 可用走分布式 TryLock（被他持返回
// ErrSyncOccupied 中止；基础设施故障原样上抛——无论哪种都无法保证互斥时
// 不写库）；未启用降级进程内互斥并告警。返回解锁闭包（调用方 defer）。
func acquireSyncLock(ctx context.Context) (func(), error) {
	lk, err := syncLockerFn()
	if err != nil {
		slog.WarnContext(ctx, "rbac: locker 未启用，权限点同步降级为进程内互斥（多实例部署需启用 locker）", "err", err)
		procSyncMu.Lock()
		return func() { procSyncMu.Unlock() }, nil
	}
	if err := lk.TryLock(ctx, syncLockKey); err != nil {
		if errors.Is(err, locker.ErrLockOccupied) {
			return nil, errors.Join(ErrSyncOccupied, err)
		}
		return nil, err
	}
	// 解锁不用调用方 ctx：同步完成时 ctx 已取消不得连坐解锁
	return func() { _ = lk.UnLock(context.WithoutCancel(ctx), syncLockKey) }, nil
}

// MountAdminRoutes 管理端全路由挂载闭包（同步命令用：把 registry 登记的
// admin 端口路由全部挂上 scratch 引擎——含本模块自身登记的路由）。
func MountAdminRoutes(router *gin.Engine) {
	for _, mount := range registry.Routes(registry.PortAdmin) {
		mount(router)
	}
}
