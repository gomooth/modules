// Package rbac Rbac 领域模块：模块资产私有，
// 其他模块仅可经 facade.go 的只读接口消费；装配入口由 modules/modules.go 清单调用。
package rbac

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	fwmod "github.com/gomooth/framework/module"
	"github.com/gomooth/xerror"

	"server-api/internal/config"
	"server-api/internal/registry"
	"server-api/modules/rbac/adminapi"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/middleware"
)

// module 模块生命周期协议实现（私有；装配清单经 Module 消费其两个相位）。
type module struct{}

// superSeedOptions super 种子配置（[modules.rbac] 私有段经 Extras）：
// heal_super_role 启动纠正开关（缺省 true）；super_user_id 入口账号
// （缺省 1，须在账号模块持有 super 角色才参与绑定）。
type superSeedOptions struct {
	Heal        bool
	SuperUserID uint
}

// superHealOptions 私有配置读取（形态同 permcheck 的 strictMode：缺省值
// 优先，类型异常按缺省处理并告警）。
func superHealOptions() superSeedOptions {
	opts := superSeedOptions{Heal: true, SuperUserID: 1}
	m, ok := config.Current().Modules["rbac"]
	if !ok {
		return opts
	}
	switch v, ok := m.Extras["heal_super_role"].(bool); {
	case ok:
		opts.Heal = v
	default:
		if raw, exists := m.Extras["heal_super_role"]; exists {
			slog.Warn("rbac: heal_super_role 配置类型异常（仅接受 bool），按默认 true 处理", "value", raw)
		}
	}
	switch v := m.Extras["super_user_id"].(type) {
	case uint:
		opts.SuperUserID = v
	case int:
		if v > 0 {
			opts.SuperUserID = uint(v)
		} else {
			slog.Warn("rbac: super_user_id 配置非法（仅接受正整数），按默认 1 处理", "value", v)
		}
	case int64:
		if v > 0 {
			opts.SuperUserID = uint(v)
		} else {
			slog.Warn("rbac: super_user_id 配置非法（仅接受正整数），按默认 1 处理", "value", v)
		}
	case float64:
		if v > 0 {
			opts.SuperUserID = uint(v)
		} else {
			slog.Warn("rbac: super_user_id 配置非法（仅接受正整数），按默认 1 处理", "value", v)
		}
	default:
		if raw, exists := m.Extras["super_user_id"]; exists {
			slog.Warn("rbac: super_user_id 配置类型异常（仅接受正整数），按默认 1 处理", "value", raw)
		}
	}
	return opts
}

// defaultRoleTitle 建号兜底默认角色名（[modules.rbac] default_role；空=未配置）。
// 读取形态同 superHealOptions：类型异常按未配置处理并告警。
func defaultRoleTitle() string {
	m, ok := config.Current().Modules["rbac"]
	if !ok {
		return ""
	}
	switch v := m.Extras["default_role"].(type) {
	case string:
		return v
	default:
		if raw, exists := m.Extras["default_role"]; exists {
			slog.Warn("rbac: default_role 配置类型异常（仅接受 string），按未配置处理", "value", raw)
		}
	}
	return ""
}

// Register 装配入口：登记面/任务/命令/消费者（由 modules/modules.go 清单调用）。
func (m *module) Register() {

	// 管理端：挂载 rbac 模块路由
	registry.RegisterRoutes(registry.PortAdmin, adminapi.Register)

	// 管理端守卫角色段反转：注入权限校验件（替换出厂 WithRole 枚举校验；
	// 卸载本模块即自动回退——注入位契约）
	registry.RegisterAdminRoleCheck(middleware.PermCheck)

	// 管理端登录资格闸反转：持任一有效角色即可登录（genre 不再参与；
	// fail-secure 契约同上）
	registry.RegisterAdminLoginGate(adminLoginGate)

	// 管理端默认角色钩子（单值注入位：account 的超管判定/自动建号链路消费；
	// 登记即接管、卸载本模块自动回退出厂默认——四函数齐备）
	registry.RegisterAdminRoleHook(newAdminRoleHook())

	// 超管种子（迁移后执行的 BootHook——幂等 FirstOrCreate）
	registry.RegisterBootHook(SeedSuper)

	// 默认数据种子（管理端作用域启动钩子：宿主经 RegisterDefaultSeed 登记了
	// 菜单树/预置角色才运行——未登记零开销）
	registry.RegisterBootHookScoped(registry.ScopeAdmin, SeedDefaults)

	// 权限点归属菜单补解析（管理端作用域启动钩子：宿主经 RegisterMenuResolver
	// 登记了解析器才运行——按路径回填 NULL 归属，路由已下线的存量行同样参与；
	// 未登记零开销）。须登记在默认数据种子之后：种子内嵌的同步先于菜单建线、
	// 归属无从解析，由本钩子在同一轮启动内补齐——每轮启动只解析这一次
	registry.RegisterBootHookScoped(registry.ScopeAdmin, func(ctx context.Context) error {
		if !core.HasMenuResolver() {
			return nil
		}
		return core.ResolvePermissionMenus(ctx)
	})

	// 存量库菜单补种命令：-mode=cmd -cmd.name=rbac:backfill-menus（菜单基线
	// 一次性建线，存量库后续版本新增页面的菜单行不会自动长出——按种子菜单树
	// 逐节点补种缺失行并补齐预置角色的菜单绑定；只加不删，管理员删除的菜单与
	// 解绑的绑定不被回填；内嵌与 rbac:sync-permissions 同源的增量同步，装后
	// 第三步，可重复执行；种子互斥锁被他持本轮跳过——与默认数据种子同款）
	registry.RegisterCommand(registry.Command{
		Name: "rbac:backfill-menus",
		Run: func(ctx context.Context, args map[string]string) error {
			res, err := BackfillMenus(ctx)
			if err != nil {
				if errors.Is(err, core.ErrSyncOccupied) {
					return xerror.NewXCode(ecode.SyncOccupied)
				}
				return err
			}
			if len(res.CreatedMenus) > 0 {
				slog.InfoContext(ctx, "rbac: menus backfilled", "created", strings.Join(res.CreatedMenus, ","))
			}
			for _, role := range sortedGrantRoles(res.GrantedMenus) {
				slog.InfoContext(ctx, "rbac: preset menu bindings granted", "role", role, "added", res.GrantedMenus[role])
			}
			return nil
		},
	})

	// 预置角色权限补授命令：-mode=cmd -cmd.name=rbac:grant-preset-permissions
	// （存量库升级后为预置角色补授新路由的权限点——种子对已存在的角色整体
	// 跳过，绑定不随权限点登记回填；只加不删，管理员收回的绑定不被回填；
	// 内嵌与 rbac:sync-permissions 同源的增量同步，装后第二步）
	registry.RegisterCommand(registry.Command{
		Name: "rbac:grant-preset-permissions",
		Run: func(ctx context.Context, args map[string]string) error {
			added, err := GrantPresetPermissions(ctx)
			if err != nil {
				if errors.Is(err, core.ErrSyncOccupied) {
					return xerror.NewXCode(ecode.SyncOccupied)
				}
				return err
			}
			for _, role := range sortedGrantRoles(added) {
				slog.InfoContext(ctx, "rbac: preset permissions granted", "role", role, "added", added[role])
			}
			return nil
		},
	})

	// 权限点同步命令：-mode=cmd -cmd.name=rbac:sync-permissions（扫管理端
	// 全路由增量入库；装后第一步）
	registry.RegisterCommand(registry.Command{
		Name: "rbac:sync-permissions",
		Run: func(ctx context.Context, args map[string]string) error {
			stats, err := core.SyncPermissions(ctx, core.MountAdminRoutes)
			if err != nil {
				if errors.Is(err, core.ErrSyncOccupied) {
					return xerror.NewXCode(ecode.SyncOccupied)
				}
				return err
			}
			slog.InfoContext(ctx, "rbac: permissions synced",
				"created", stats.Created, "updated", stats.Updated, "exists", stats.Exists,
				"merged", stats.Merged, "moved_bindings", stats.MovedBindings,
				"retired", stats.Retired, "retired_bindings", stats.RetiredBindings)
			return nil
		},
	})

	// NOTE: 新面登记加在此处之前
	// NOTE: 新任务登记加在此处之前
	// NOTE: 新命令登记加在此处之前
	// NOTE: 新消费者登记加在此处之前

	registerMigration()
}

// Release 释放模块资源（当前无模块级资源）。
func (m *module) Release(ctx context.Context) error {
	return nil
}

// Module 模块生命周期实例（清单唯一消费；本行即编译期闭环点：缺任一方法编译失败）。
var Module fwmod.IModule = &module{}
