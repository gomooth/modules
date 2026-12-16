// Package rbac Rbac 领域模块：模块资产私有，
// 其他模块仅可经 facade.go 的只读接口消费；装配入口由 modules/modules.go 清单调用。
package rbac

import (
	"context"
	"errors"
	"log/slog"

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

	// 超管种子（迁移后执行的 BootHook——幂等 FirstOrCreate）
	registry.RegisterBootHook(SeedSuper)

	// 权限点归属菜单补解析（管理端作用域启动钩子：宿主经 RegisterMenuResolver
	// 登记了解析器才运行——路由驱动回填 NULL 归属；未登记零开销）
	registry.RegisterBootHookScoped(registry.ScopeAdmin, func(ctx context.Context) error {
		if !core.HasMenuResolver() {
			return nil
		}
		return core.ResolvePermissionMenus(ctx)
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
				"merged", stats.Merged, "moved_bindings", stats.MovedBindings)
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
