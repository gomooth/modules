package core

import (
	"context"
	"log/slog"
	"strings"
	"sync"

	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
)

// 权限点归属菜单：解析器由宿主经根包 RegisterMenuResolver 注入（映射表属
// 宿主，市场不内置），两个解析时机共用同一解析器——
//   - 同步建行（SyncPermissions）：新建权限点行时写入归属；
//   - 启动补解析（ResolvePermissionMenus，管理端 BootHook）：回填历史 NULL 行。
//
// 归属只供展示分组，授权链不读它：解析缺失永不报错。

// MenuResolver 权限点归属菜单解析器：入参为剥离端口段的 API 路径（AdminAPIPath
// 形态），返回菜单路径与是否命中；最长前缀命中由注入方自行实现。
type MenuResolver func(apiPath string) (menuPath string, ok bool)

// 包级登记的解析器（根包 RegisterMenuResolver 调用位；SyncPermissions 未传
// 对应选项时取登记值）。登记发生在装配期、读取在同步/启动期，互斥保读写隔离。
var (
	menuResolverMu sync.RWMutex
	menuResolver   MenuResolver
)

// SetMenuResolver 登记/注销（nil=注销）包级归属解析器。
func SetMenuResolver(r MenuResolver) {
	menuResolverMu.Lock()
	defer menuResolverMu.Unlock()
	menuResolver = r
}

// HasMenuResolver 是否已登记归属解析器（启动钩子按此门控——未登记零开销）。
func HasMenuResolver() bool {
	menuResolverMu.RLock()
	defer menuResolverMu.RUnlock()
	return menuResolver != nil
}

// registeredMenuResolver 当前登记的解析器（未登记返回 nil）。
func registeredMenuResolver() MenuResolver {
	menuResolverMu.RLock()
	defer menuResolverMu.RUnlock()
	return menuResolver
}

// menuIndex 菜单 path→id 索引（归属解析查找底表）。
type menuIndex map[string]uint

// buildMenuIndex 菜单行集建 path→id 索引（空 path 跳过——按钮级无路由）。
func buildMenuIndex(menus []model.Menu) menuIndex {
	idx := make(menuIndex, len(menus))
	for _, m := range menus {
		if m.Path != "" {
			idx[m.Path] = m.ID
		}
	}
	return idx
}

// AdminAPIPath 剥离管理端端口段：目录隔离的挂载路径含 /admin 前缀，归属解析
// 入参统一为剥离端口段的路径；无端口段（域名隔离形态）原样返回。
func AdminAPIPath(path string) string {
	if strings.HasPrefix(path, "/admin/") {
		return strings.TrimPrefix(path, "/admin")
	}
	return path
}

// resolveMenuID 解析 API 路径的归属菜单 id（同步建行路径）：未注入解析器、
// 映射未命中或菜单缺行均静默返回 nil——建行不出声，缺失归启动补解析兜底。
func resolveMenuID(idx menuIndex, r MenuResolver, apiPath string) *uint {
	if r == nil {
		return nil
	}
	menuPath, ok := r(apiPath)
	if !ok || menuPath == "" {
		return nil
	}
	if id, hit := idx[menuPath]; hit {
		return &id
	}
	return nil
}

// ResolvePermissionMenus 启动补解析（管理端 BootHook 体，仅在宿主已登记解析器
// 时运行）：取「归属未解析」的全部 API 权限点行按路径改写——候选两类：NULL
// （未解析），或悬空（指向已软删/不存在的菜单——页面改造删旧页建新页后旧
// 归属失效，授权树里照旧挂在已删菜单下，须重解析）。不路由驱动：路由已下线
// 的存量行（端点被新接口取代后从路由表移除，权限点行保留）同样参与，否则
// 这类行永远停在未归属。页面入口点归属随页面（同编辑锁）：NULL 是设计态
// （建线前同步的入口点）不回填；悬空（指向已删菜单的旧入口）改指现行引用
// 它的活菜单、不走前缀解析。其余行已钉 0 与指向活菜单的值绝不动；解析不到
// （映射未命中或菜单缺行）保持原值不动——悬空行不改成 NULL，解析成功才改写。
func ResolvePermissionMenus(ctx context.Context) error {
	resolver := registeredMenuResolver()
	if resolver == nil {
		return nil
	}

	permDAO := dao.NewPermission()
	rows, err := permDAO.ListUnresolvedAPIPoints(ctx)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}

	// 全量菜单一次读出：path→id 索引 + 入口点→引用菜单映射（入口归属随页面）
	menus, err := dao.NewMenu().AllIncludeDisabled(ctx)
	if err != nil {
		return err
	}
	idx := buildMenuIndex(menus)
	entry := make(map[uint]uint)
	for _, m := range menus {
		if m.PermissionID > 0 {
			if prev, dup := entry[m.PermissionID]; dup {
				// 异常种子态：同一入口权限点被多个活菜单引用——取最小 id
				// （确定性，不随读取序漂移）并告警暴露，勿静默末者胜
				if m.ID < prev {
					entry[m.PermissionID] = m.ID
				}
				slog.WarnContext(ctx, "rbac: multiple live menus reference one permission entry",
					"permission_id", m.PermissionID, "menu_id", m.ID, "kept_menu_id", entry[m.PermissionID])
				continue
			}
			entry[m.PermissionID] = m.ID
		}
	}

	var filled int
	for _, row := range rows {
		if ownerID, isEntry := entry[row.ID]; isEntry {
			// 入口点：归属随页面——现行引用它的活菜单即正确归属；仅悬空
			// 旧指针在此修正（NULL 设计态与活归属都不动，同编辑锁语义）。
			// NULL 设计态在内存跳过：守护式 UPDATE 对 NULL 恒不命中，
			// 免每次启动按页面菜单数空转写
			if row.MenuID == nil {
				continue
			}
			updated, derr := permDAO.UpdateMenuIDIfDangling(ctx, row.ID, ownerID)
			if derr != nil {
				return derr
			}
			if updated {
				filled++
			}
			continue
		}
		menuPath, ok := resolver(AdminAPIPath(row.Path))
		if !ok || menuPath == "" {
			continue
		}
		menuID, hit := idx[menuPath]
		if !hit {
			slog.WarnContext(ctx, "rbac: menu resolver hit but menu row missing, keep unresolved",
				"permission_id", row.ID, "api_path", row.Path, "menu_path", menuPath)
			continue
		}
		updated, err := permDAO.UpdateMenuIDIfUnresolved(ctx, row.ID, menuID)
		if err != nil {
			return err
		}
		if updated {
			filled++
		}
	}
	if filled > 0 {
		slog.InfoContext(ctx, "rbac: permission menus backfilled", "filled", filled)
	}
	return nil
}
