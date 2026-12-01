package rbac

import (
	"context"
	"log/slog"

	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
)

// SeedSuper 初始化超管角色与 ID=1 绑定（幂等 FirstOrCreate：重复启动
// 不重复创建；由模块 Register 经 registry.RegisterBootHook 挂载——
// 迁移后执行）。与 account 侧 genre=super 种子双轨对齐。
func SeedSuper(ctx context.Context) error {
	roleDAO := dao.NewRole()
	bindDAO := dao.NewRbacUserRole()

	// super 角色按保留名定位（title 唯一索引兜底并发；并发首启撞唯一
	// 索引时按已建处理——重查）
	super, err := roleDAO.FirstByTitle(ctx, core.RoleSuper)
	if err != nil {
		// 不存在则建：启用态 + 全部数据范围
		super = &model.Role{
			Title:     core.RoleSuper,
			State:     1,
			DataScope: attr.DataScopeAll,
		}
		if err := roleDAO.Create(ctx, super); err != nil {
			// 并发窗口：另一实例已建——重查复用（赋回外层，role_id 才有效）
			var rerr error
			super, rerr = roleDAO.FirstByTitle(ctx, core.RoleSuper)
			if rerr != nil {
				return err
			}
		}
	}

	// ID=1 绑定（软引用 account 种子超管）
	if err := bindDAO.BindFirstOrCreate(ctx, 1, super.ID); err != nil {
		return err
	}
	return nil
}

// adminLoginGate 管理端登录资格闸（registry.RegisterAdminLoginGate 注入）：
// 持任一有效启用角色即准许；无绑定或查询失败拒绝（fail-secure——
// 契约见registry.RegisterAdminLoginGate 注释）。细粒度授权由守卫
// 角色段（PermCheck）负责——两层职责分离。
func adminLoginGate(ctx context.Context, userID uint) bool {
	roles, err := core.RolesOfUserCached(ctx, userID)
	if err != nil {
		slog.ErrorContext(ctx, "rbac: admin login gate query failed (deny)",
			"user_id", userID, "err", err.Error())
		return false
	}
	return len(roles) > 0
}
