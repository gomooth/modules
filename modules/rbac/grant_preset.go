package rbac

import (
	"context"
	"log/slog"
	"sort"

	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
)

// presetRoleRefs 补授清单中的一行：预置角色名 + 权限点引用集（跨种子同名
// 合并，保持首次出现序）。
type presetRoleRefs struct {
	title string
	refs  []string
}

// collectPresetRoleRefs 汇总全部登记种子的预置角色清单（登记序；同名跨种子
// 合并权限引用）。super 保留名不进清单（super 角色全权短路、授权接口亦拒绝
// 调整，补授无从谈起；种子侧同名单独告警）。
func collectPresetRoleRefs(seeds []DefaultSeed) []presetRoleRefs {
	var out []presetRoleRefs
	index := make(map[string]int)
	for _, s := range seeds {
		for _, rs := range s.RoleSeeds() {
			if rs.Title == core.RoleSuper {
				continue
			}
			if i, ok := index[rs.Title]; ok {
				out[i].refs = append(out[i].refs, rs.Permissions...)
				continue
			}
			index[rs.Title] = len(out)
			out = append(out, presetRoleRefs{title: rs.Title, refs: append([]string(nil), rs.Permissions...)})
		}
	}
	return out
}

// GrantPresetPermissions 预置角色权限补授（命令 rbac:grant-preset-permissions
// 的实现体）：存量库升级后为预置角色补授新路由的权限点绑定——种子对已存在
// 的角色整体跳过（一次性种子语义），角色绑定不随权限点登记回填，本函数补上
// 这一段。只加不删：管理员手工收回的绑定、清单外的既有绑定一律不动；角色
// 不存在静默跳过（不建角色——建角色是种子的事）。步骤：
//  1. 权限点增量同步（与 rbac:sync-permissions 命令同源：新增路由的权限点行
//     须先在库，绑定才解析得到；全程持同步互斥锁，被他持报 ErrSyncOccupied）；
//  2. 汇总全部登记种子的预置角色清单（未登记种子 → 空清单，同步照做、补授
//     空转）；
//  3. 权限引用经 newSeedPermissionResolver 同源解析（目录/域名隔离两形态
//     归一，未解析的引用告警列出）；
//  4. 逐角色补授（dao 只加不删），返回 roleTitle → 补授条数；
//  5. 权限集缓存全失效（授权变更即时生效）。
func GrantPresetPermissions(ctx context.Context) (map[string]int, error) {
	if _, err := core.SyncPermissions(ctx, core.MountAdminRoutes); err != nil {
		return nil, err
	}

	seeds := registeredDefaultSeeds()
	roles := collectPresetRoleRefs(seeds)

	// 与种子同源的引用解析：两形态归一预解析进内存，逐角色回调纯内存查找
	resolve, err := newSeedPermissionResolver(ctx, seeds)
	if err != nil {
		return nil, err
	}

	out := make(map[string]int, len(roles))
	for _, r := range roles {
		added, err := dao.NewRole().GrantPermissions(ctx, r.title, r.refs, resolve.resolve)
		if err != nil {
			return nil, err
		}
		out[r.title] = added
	}

	if err := core.InvalidatePermSet(ctx); err != nil {
		return nil, err
	}

	// 汇总留痕（与 sync-permissions 命令日志同形态的汇总行）：无种子或绑定
	// 已全补齐（零新增）的空转出口同样打一行——运维据此确认命令确实执行过；
	// 逐角色明细由命令闭包按稳定序输出
	var granted int
	for _, n := range out {
		granted += n
	}
	slog.InfoContext(ctx, "rbac: preset permissions granted summary", "roles", len(out), "added", granted)
	return out, nil
}

// sortedGrantRoles 补授结果的稳定输出序（角色名字典序——map 遍历序不定，
// 命令日志按此输出）。
func sortedGrantRoles(added map[string]int) []string {
	roles := make([]string, 0, len(added))
	for role := range added {
		roles = append(roles, role)
	}
	sort.Strings(roles)
	return roles
}
