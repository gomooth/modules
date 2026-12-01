// Package rbac Rbac 领域模块：模块资产私有，
// 其他模块仅可经 facade.go 的只读接口消费；装配入口由 modules/modules.go 清单调用。
package rbac

import (
	"context"
	"log/slog"

	fwmod "github.com/gomooth/framework/module"

	"server-api/internal/registry"
	"server-api/modules/rbac/adminapi"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/middleware"
)

// module 模块生命周期协议实现（私有；装配清单经 Module 消费其两个相位）。
type module struct{}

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

	// 权限点同步命令：-mode=cmd -cmd.name=rbac:sync-permissions（扫管理端
	// 全路由增量入库；装后第一步）
	registry.RegisterCommand(registry.Command{
		Name: "rbac:sync-permissions",
		Run: func(ctx context.Context, args map[string]string) error {
			stats, err := core.SyncPermissions(ctx, core.MountAdminRoutes)
			if err != nil {
				return err
			}
			slog.InfoContext(ctx, "rbac: permissions synced",
				"created", stats.Created, "exists", stats.Exists)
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
