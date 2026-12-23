package rbac

import (
	"context"
	"errors"
	"log/slog"

	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
)

// BackfillMenusResult 补种结果：补建的菜单 path（建线序）与逐预置角色的菜单
// 绑定补齐条数。
type BackfillMenusResult struct {
	// CreatedMenus 补建的菜单行 path（父先于子；幂等重跑为空）。
	CreatedMenus []string
	// GrantedMenus 预置角色 → 菜单绑定补齐条数（清单全部角色在集内，零补绑计 0）。
	GrantedMenus map[string]int
}

// presetRoleMenus 补绑清单中的一行：预置角色名 + 菜单引用集（跨种子同名合并，
// 保持首次出现序）。
type presetRoleMenus struct {
	title string
	paths []string
}

// collectPresetRoleMenus 汇总全部登记种子的预置角色菜单引用清单（登记序；同名
// 跨种子合并引用）。super 保留名不进清单（super 角色全权短路，菜单绑定无从
// 谈起）。
func collectPresetRoleMenus(seeds []DefaultSeed) []presetRoleMenus {
	var out []presetRoleMenus
	index := make(map[string]int)
	for _, s := range seeds {
		for _, rs := range s.RoleSeeds() {
			if rs.Title == core.RoleSuper {
				continue
			}
			if i, ok := index[rs.Title]; ok {
				out[i].paths = append(out[i].paths, rs.Menus...)
				continue
			}
			index[rs.Title] = len(out)
			out = append(out, presetRoleMenus{title: rs.Title, paths: append([]string(nil), rs.Menus...)})
		}
	}
	return out
}

// BackfillMenus 存量库菜单补种（命令 rbac:backfill-menus 的实现体）：菜单基线
// 一次性建线（菜单表含软删非空即整段跳过），存量库后续版本新增页面的菜单行不会
// 自动长出，本函数按登记种子的菜单树逐节点补种缺失行，并补齐预置角色的菜单绑定
// ——菜单行缺行时绑定无从解析，两者是同一缺口的两段。步骤：
//  1. 取种子互斥锁（rbac:seed-defaults，与默认数据种子同款）：补种与基线建线写
//     同一张菜单表，两实例并发补种的「读-建」窗口会产生重复行（path 无唯一索引
//     兜底），整段补种（含补绑）持同一把锁串行化；被他持本轮跳过——另一实例正在
//     执行同一份数据面，本轮本就无需再做，重跑即完成（幂等语义）；
//  2. 权限点增量同步（与 rbac:sync-permissions / rbac:grant-preset-permissions
//     命令同源：补建页面的入口权限点行须先在库，permission_id 才解析得到；全程
//     持同步互斥锁，被他持报 ErrSyncOccupied）；
//  3. 汇总全部登记种子的菜单树与预置角色菜单引用（未登记种子 → 空清单，同步
//     照做、补种空转）；
//  4. 入口权限点引用经 newSeedPermissionResolver 同源预解析（与种子建线同一
//     口径：页面入口落 permission_id，解析不到落 0 不阻断）；
//  5. 菜单行补种（dao.BackfillMissing：按 path 含软删查，已存在即跳过——
//     绝不复活被删菜单、绝不覆盖管理员改名/调序/隐藏；软删父下的缺行子不补；
//     空 path 节点无法按 path 幂等匹配，不补）；
//  6. 预置角色菜单绑定补齐（dao.GrantMenus 只加不删；软删绑定 = 管理员显式
//     解绑，不静默回填）；
//  7. 权限点归属补解析（宿主登记了解析器才跑——本轮建出的菜单行本轮即被
//     归属，不等下次重启）；
//  8. 权限集缓存全失效（菜单/用户菜单缓存同键空间，版本 bump 即全失效）；
//     出口打一行汇总（created/roles/granted，空转同样留痕，形态同补授命令）。
func BackfillMenus(ctx context.Context) (BackfillMenusResult, error) {
	release, err := core.AcquireSeedLock(ctx)
	if err != nil {
		if errors.Is(err, core.ErrSeedLockOccupied) {
			slog.WarnContext(ctx, "rbac: 菜单补种正由另一实例执行，本轮跳过")
			return BackfillMenusResult{}, nil
		}
		return BackfillMenusResult{}, err
	}
	defer release()

	if _, err := core.SyncPermissions(ctx, core.MountAdminRoutes); err != nil {
		return BackfillMenusResult{}, err
	}

	seeds := registeredDefaultSeeds()
	baseline, _ := aggregateMenuTrees(seeds)

	// 入口权限点引用预解析（事务外；解析不到的引用告警列出、入口落 0 不阻断）
	resolve, err := newSeedPermissionResolver(ctx, seeds)
	if err != nil {
		return BackfillMenusResult{}, err
	}

	created, err := dao.NewMenu().BackfillMissing(ctx, baseline, resolve.resolve)
	if err != nil {
		return BackfillMenusResult{}, err
	}

	// 角色菜单绑定补齐：path 索引取补种后的全量读——本轮建出的行即刻可解析
	menuResolve, err := newSeedMenuResolver(ctx, seeds)
	if err != nil {
		return BackfillMenusResult{}, err
	}
	granted := make(map[string]int)
	for _, r := range collectPresetRoleMenus(seeds) {
		added, err := dao.NewRole().GrantMenus(ctx, r.title, r.paths, menuResolve.resolve)
		if err != nil {
			return BackfillMenusResult{}, err
		}
		granted[r.title] = added
	}

	if core.HasMenuResolver() {
		if err := core.ResolvePermissionMenus(ctx); err != nil {
			return BackfillMenusResult{}, err
		}
	}
	if err := core.InvalidatePermSet(ctx); err != nil {
		return BackfillMenusResult{}, err
	}
	// 出口汇总留痕（与补授命令同口径）：空转（无种子或缺行已补齐）同样打一行
	// ——运维据此确认命令确实执行过；逐角色明细由命令闭包按稳定序输出
	var total int
	for _, n := range granted {
		total += n
	}
	slog.InfoContext(ctx, "rbac: menus backfilled summary",
		"created", len(created), "roles", len(granted), "granted", total)
	return BackfillMenusResult{CreatedMenus: created, GrantedMenus: granted}, nil
}
