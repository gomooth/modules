package rbac

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"

	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
)

// 宿主侧种子类型的根包形态：model/attr 属模块私有（internal），modules/rbac
// 之外 import 不到——根包以别名导出，宿主只 import 根包即可构造 DefaultSeed
// 两方法的返回值。别名与模块内类型同一（非新类型），零转换。
type (
	// MenuSeed 菜单树种子节点（= model.MenuSeed）。
	MenuSeed = model.MenuSeed
	// RoleSeed 预置角色种子（= model.RoleSeed）。
	RoleSeed = model.RoleSeed
	// MenuType 菜单类型（MenuSeed.Type 的类型，= attr.MenuType）。
	MenuType = attr.MenuType
	// DataScope 数据权限范围（RoleSeed.DataScope 的类型，= attr.DataScope）。
	DataScope = attr.DataScope
)

// 菜单类型（MenuSeed.Type 取值）。
const (
	MenuTypeDirectory = attr.MenuTypeDirectory // 目录（布局节点）
	MenuTypePage      = attr.MenuTypePage      // 菜单（路由页面）
	MenuTypeButton    = attr.MenuTypeButton    // 按钮（权限点绑定）
)

// 数据权限范围（RoleSeed.DataScope 取值）。
const (
	DataScopeAll                 = attr.DataScopeAll                 // 全部
	DataScopeSelfDept            = attr.DataScopeSelfDept            // 本部门
	DataScopeSelfDeptAndChildren = attr.DataScopeSelfDeptAndChildren // 本部门及下级
	DataScopeCustom              = attr.DataScopeCustom              // 自定义部门集
)

// DefaultSeed 宿主默认数据种子：菜单树基线与预置角色的数据源（数据属宿主，
// 模块不内置任何宿主数据）。经 RegisterDefaultSeed 登记，管理端启动钩子
// SeedDefaults 消费。宿主以根包形态构造返回值：MenuSeed/RoleSeed 别名与
// MenuType*/DataScope* 常量。
type DefaultSeed interface {
	// MenuTree 菜单树基线（菜单表为空——含软删行——时一次性建线；空=不建）。
	MenuTree() []model.MenuSeed
	// RoleSeeds 预置角色（按名含软删不存在才建；空=不建）。
	RoleSeeds() []model.RoleSeed
}

// 包级登记的种子（根包 RegisterDefaultSeed 调用位；追加型按登记序消费）。
// 登记发生在装配期、读取在启动期，互斥保读写隔离。
var (
	defaultSeedsMu sync.RWMutex
	defaultSeeds   []DefaultSeed
)

// RegisterDefaultSeed 登记默认数据种子（装配期调用；追加型，按登记序消费；
// nil 忽略）。
func RegisterDefaultSeed(s DefaultSeed) {
	if s == nil {
		return
	}
	defaultSeedsMu.Lock()
	defer defaultSeedsMu.Unlock()
	defaultSeeds = append(defaultSeeds, s)
}

// ResetDefaultDataForTest 清空宿主登记的默认数据槽（种子切片、标题解析器链、
// 菜单解析器、路由过滤器；测试专用：宿主测试包逐用例重登记前调用，生产禁止
// 调用）。
func ResetDefaultDataForTest() {
	defaultSeedsMu.Lock()
	defaultSeeds = nil
	defaultSeedsMu.Unlock()
	core.SetMenuResolver(nil)
	core.ResetTitleResolvers()
	core.ResetRouteFilters()
}

// registeredDefaultSeeds 登记快照（切片副本）。
func registeredDefaultSeeds() []DefaultSeed {
	defaultSeedsMu.RLock()
	defer defaultSeedsMu.RUnlock()
	out := make([]DefaultSeed, len(defaultSeeds))
	copy(out, defaultSeeds)
	return out
}

// SeedDefaults 管理端默认数据种子（ScopeAdmin 启动钩子；迁移与超管种子之后
// 执行）。一次性幂等——重启绝不覆盖管理员手工修改：
//  1. 未登记任何种子 → 空转（不取锁、不同步、零写入）；
//  2. 取种子互斥锁（rbac:seed-defaults）：被他持即本轮跳过（另一实例正在
//     种——告警返回 nil，不写库）；
//  3. 权限点增量同步（与 rbac:sync-permissions 命令同源：角色绑定与页面
//     入口引用的权限点行须先存在）；未解析的引用告警列出（入口与绑定按 0
//     跳过不阻断）；
//  4. 菜单基线聚合一次落库：全部登记种子的菜单树按登记序拼接为一份基线——
//     菜单表为空（含软删行）则全部种子同事务建线（同生同滚）；非空则整段
//     跳过并记 Info 提示（稳态预期行为——菜单建成后的每次重启都如此，不告警；
//     逐种子建线会让后续种子的菜单被「表非空」规则静默吞掉，且此后任何重启
//     都补不回）；
//  5. 逐种子建预置角色与菜单绑定、权限绑定（按名幂等；同名含软删已存在即跳过；
//     菜单引用按建线后一次全量读的 path 索引解析、权限引用按双形态解析，缺行
//     告警跳过不阻断；super 保留名的种子拒建并告警——super 角色由超管种子独占
//     维护）；
//  6. 权限集缓存全失效。
//
// 权限点归属补解析不在此执行：内嵌同步先于菜单建线，同步期归属无从解析，
// 补解析由登记在本钩子之后的管理端启动钩子（RegisterMenuResolver 登记了
// 解析器才运行）统一完成——同一轮启动内本轮建出的菜单即被归属，且只解析一次。
func SeedDefaults(ctx context.Context) error {
	seeds := registeredDefaultSeeds()
	if len(seeds) == 0 {
		return nil
	}
	release, err := core.AcquireSeedLock(ctx)
	if err != nil {
		if errors.Is(err, core.ErrSeedLockOccupied) {
			slog.WarnContext(ctx, "rbac: 默认数据种子正由另一实例执行，本轮跳过")
			return nil
		}
		return err
	}
	defer release()

	// 内嵌同步被他占即中止启动而非跳过：种子的角色绑定与页面入口按权限点行
	// 解析，行尚未建出时跳过会建出没有绑定的角色，而角色按名幂等、此后重启
	// 不再补绑定——缺失就此固化。种子锁自身的占用只告警是另一回事：那意味着
	// 另一实例正在执行同一份种子（含它自己的同步），本轮本就无需再做。
	if _, err := core.SyncPermissions(ctx, core.MountAdminRoutes); err != nil {
		return err
	}

	// 入口与绑定引用的权限点在写库前一次解析进内存（事务内回调不触库）
	resolve, err := newSeedPermissionResolver(ctx, seeds)
	if err != nil {
		return err
	}

	baseline, contributors := aggregateMenuTrees(seeds)
	if len(baseline) > 0 {
		created, err := dao.NewMenu().CreateBaseline(ctx, baseline, resolve.resolve)
		if err != nil {
			return err
		}
		if created {
			slog.InfoContext(ctx, "rbac: 默认菜单树基线已初始化", "seeds", contributors)
		} else {
			// 稳态提示而非告警：菜单建成后每次重启都走到这里
			slog.InfoContext(ctx, "rbac: 默认菜单基线未应用——菜单表已有数据（含软删行），已登记种子的菜单树不会补建",
				"seeds", contributors)
		}
	}
	// 菜单 path 索引：建线之后取一次全量读——本轮建出的菜单行即刻可参与预置
	// 角色的菜单绑定解析（无菜单引用零查询）
	menuResolve, err := newSeedMenuResolver(ctx, seeds)
	if err != nil {
		return err
	}
	for _, s := range seeds {
		for _, rs := range s.RoleSeeds() {
			if rs.Title == core.RoleSuper {
				slog.WarnContext(ctx, "rbac: 预置角色种子使用 super 保留名，拒建（super 角色由超管种子独占维护）")
				continue
			}
			created, err := dao.NewRole().CreateRoleWithBindings(ctx, rs, resolve.resolve, menuResolve.resolve)
			if err != nil {
				return err
			}
			if created {
				slog.InfoContext(ctx, "rbac: 预置角色已创建", "role", rs.Title)
			}
		}
	}
	return core.InvalidatePermSet(ctx)
}

// aggregateMenuTrees 全部登记种子的菜单树按登记序拼接为一份基线；返回拼接
// 结果与贡献了非空菜单树的种子数（空树种子不计）。
func aggregateMenuTrees(seeds []DefaultSeed) ([]model.MenuSeed, int) {
	var out []model.MenuSeed
	contributors := 0
	for _, s := range seeds {
		tree := s.MenuTree()
		if len(tree) == 0 {
			continue
		}
		out = append(out, tree...)
		contributors++
	}
	return out, contributors
}

// seedPermissionResolver 种子引用 → 权限点 id 的解析回调（CreateBaseline 与
// CreateRoleWithBindings 的 resolvePermission 入参）。全部引用在写库前一次
// 解析进内存：事务内回调不触库（连接池小的形态下事务内另取连接会自等），
// 解析期的读错误在写库前上抛。引用键按 model.NormalizeAPIPoint 归一——种子
// 字面量与库内行的端口段差异（目录隔离 / 域名隔离两形态）在此吸收。
type seedPermissionResolver struct {
	ids map[string]uint
}

// newSeedPermissionResolver 预解析全部种子的权限点引用（无引用零查询）；未
// 解析的引用告警列出——对应入口与绑定按 0 跳过，但宿主笔误或路由未同步必须
// 可诊断。无空格的畸形引用（切不出方法与路径）无从解析，同样列入告警而非
// 静默丢弃。
func newSeedPermissionResolver(ctx context.Context, seeds []DefaultSeed) (*seedPermissionResolver, error) {
	refs, unresolved := seedPermissionRefs(seeds)
	r := &seedPermissionResolver{ids: make(map[string]uint, len(refs))}
	if len(refs) > 0 {
		permDAO := dao.NewPermission()
		for _, ref := range refs {
			method, path, _ := strings.Cut(ref, " ")
			found := false
			// 双形态定位：先按字面形态查，未命中再查另一端口隔离形态
			for _, variant := range model.APIPointPathVariants(path) {
				p, err := permDAO.FirstByAPIPoint(ctx, method, variant)
				if err != nil {
					return nil, err
				}
				if p == nil {
					continue
				}
				r.ids[model.NormalizeAPIPoint(method, path)] = p.ID
				found = true
				break
			}
			if !found {
				unresolved = append(unresolved, ref)
			}
		}
	}
	if len(unresolved) > 0 {
		slog.WarnContext(ctx, "rbac: 默认数据种子的权限点引用未解析（入口与绑定跳过）", "refs", strings.Join(unresolved, ", "))
	}
	return r, nil
}

// resolve 纯内存查找（事务内调用安全）；未解析到的引用返回 (0, false)。
func (r *seedPermissionResolver) resolve(method, path string) (uint, bool) {
	id, ok := r.ids[model.NormalizeAPIPoint(method, path)]
	return id, ok
}

// seedMenuResolver 种子菜单引用 → 菜单行 id 的解析回调（CreateRoleWithBindings
// 的 resolveMenu 入参）。全部引用在建角色前经一次菜单全量读建 path 索引解析
// 进内存：事务内回调不触库；本轮基线建出的菜单行在建线之后取索引，即刻可解析。
type seedMenuResolver struct {
	ids map[string]uint
}

// newSeedMenuResolver 预解析全部种子的菜单引用（无引用零查询）。菜单行取含
// 停用全量——停用菜单绑定后由用户菜单树的停用剪枝隐藏、启用即生效；软删行
// 经 gorm 作用域不参与。未解析的引用告警列出——对应绑定按跳过处理，但宿主
// 笔误必须可诊断；空引用不计。
func newSeedMenuResolver(ctx context.Context, seeds []DefaultSeed) (*seedMenuResolver, error) {
	refs := seedMenuRefs(seeds)
	r := &seedMenuResolver{ids: make(map[string]uint, len(refs))}
	if len(refs) == 0 {
		return r, nil
	}
	menus, err := dao.NewMenu().AllIncludeDisabled(ctx)
	if err != nil {
		return nil, err
	}
	idx := make(map[string]uint, len(menus))
	for _, m := range menus {
		if m.Path != "" {
			idx[m.Path] = m.ID
		}
	}
	var unresolved []string
	for _, ref := range refs {
		if id, ok := idx[ref]; ok {
			r.ids[ref] = id
		} else {
			unresolved = append(unresolved, ref)
		}
	}
	if len(unresolved) > 0 {
		slog.WarnContext(ctx, "rbac: 默认数据种子的菜单引用未解析（角色菜单绑定跳过）", "refs", strings.Join(unresolved, ", "))
	}
	return r, nil
}

// resolve 纯内存查找（事务内调用安全）；未解析到的引用返回 (0, false)。
func (r *seedMenuResolver) resolve(path string) (uint, bool) {
	id, ok := r.ids[path]
	return id, ok
}

// seedMenuRefs 全部种子角色的菜单引用集（去重、保持首次出现序；空引用不计）。
func seedMenuRefs(seeds []DefaultSeed) []string {
	seen := make(map[string]struct{})
	var refs []string
	for _, s := range seeds {
		for _, rs := range s.RoleSeeds() {
			for _, ref := range rs.Menus {
				if ref == "" {
					continue
				}
				if _, dup := seen[ref]; dup {
					continue
				}
				seen[ref] = struct{}{}
				refs = append(refs, ref)
			}
		}
	}
	return refs
}

// seedPermissionRefs 全部种子的权限点引用：返回可解析引用集（"METHOD /path"，
// 按归一键去重、保持首次出现序）与无空格的畸形引用集（原样去重，置于未解析
// 之首）。空引用（页面无入口）不计。菜单入口只收页面节点的引用——目录/按钮
// 节点即使写了引用字面量也从不被消费（建线只给页面节点落入口），不计入解析
// 与告警。
func seedPermissionRefs(seeds []DefaultSeed) (refs, malformed []string) {
	seen := make(map[string]struct{})
	seenMalformed := make(map[string]struct{})
	add := func(ref string) {
		method, path, ok := strings.Cut(ref, " ")
		if !ok {
			if ref == "" {
				return
			}
			if _, dup := seenMalformed[ref]; dup {
				return
			}
			seenMalformed[ref] = struct{}{}
			malformed = append(malformed, ref)
			return
		}
		key := model.NormalizeAPIPoint(method, path)
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		refs = append(refs, ref)
	}
	for _, s := range seeds {
		var walk func(nodes []model.MenuSeed)
		walk = func(nodes []model.MenuSeed) {
			for _, n := range nodes {
				if n.Type == attr.MenuTypePage {
					add(n.Permission)
				}
				walk(n.Children)
			}
		}
		walk(s.MenuTree())
		for _, rs := range s.RoleSeeds() {
			for _, ref := range rs.Permissions {
				add(ref)
			}
		}
	}
	return refs, malformed
}
