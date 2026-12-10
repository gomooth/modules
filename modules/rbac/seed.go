package rbac

import (
	"context"
	"errors"
	"log/slog"

	"gorm.io/gorm"

	"server-api/modules/account"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
)

// SeedSuper 初始化超管角色与入口账号绑定（幂等；由模块 Register 经
// registry.RegisterBootHook 挂载——迁移后执行）。语义：
//
//  1. super 行不存在：新建（启用态+全部数据范围）并绑定——首启语义，
//     不受纠正开关控制；
//  2. super 行被软删：复活原行（标题唯一索引连软删行一起算，新建必撞
//     唯一索引导致启动失败）；
//  3. super 行被停用：纠正回启用态；
//  4. 入口账号绑定缺失/被软删：经账号模块确认该账号持有 super 角色后
//     重建绑定（不满足则不绑定并告警）；
//  5. 2-4 受 [modules.rbac].heal_super_role 开关控制（缺省 true）：关闭时
//     只检查告警不修复；发生过纠正即失效权限缓存。
func SeedSuper(ctx context.Context) error {
	roleDAO := dao.NewRole()
	bindDAO := dao.NewRbacUserRole()
	opts := superHealOptions()
	changed := false

	// super 角色按保留名定位（标题唯一索引连软删行一起算——定位须含软删行）
	super, err := roleDAO.FirstByTitleUnscoped(ctx, core.RoleSuper)
	switch {
	case err != nil && !errors.Is(err, gorm.ErrRecordNotFound):
		return err

	case errors.Is(err, gorm.ErrRecordNotFound):
		// 不存在则建：启用态 + 全部数据范围（首启不受开关控制）
		super = &model.Role{
			Title:     core.RoleSuper,
			State:     1,
			DataScope: attr.DataScopeAll,
		}
		if err := roleDAO.Create(ctx, super); err != nil {
			// 并发窗口：另一实例已建——重查复用（赋回外层，role_id 才有效）
			var rerr error
			super, rerr = roleDAO.FirstByTitleUnscoped(ctx, core.RoleSuper)
			if rerr != nil {
				return err
			}
		}
		changed = true

	default:
		if super.DeletedAt.Valid {
			if !opts.Heal {
				slog.WarnContext(ctx, "rbac: super 角色被删除且纠正开关关闭，仅告警不修复",
					"role_id", super.ID)
			} else if err := roleDAO.Restore(ctx, super.ID); err != nil {
				return err
			} else {
				slog.InfoContext(ctx, "rbac: super 角色被删除，已复活软删行", "role_id", super.ID)
				changed = true
			}
		}
		if super.State != 1 {
			if !opts.Heal {
				slog.WarnContext(ctx, "rbac: super 角色被停用且纠正开关关闭，仅告警不修复",
					"role_id", super.ID)
			} else if err := roleDAO.Update(ctx, super.ID, &model.Role{State: 1}, "state"); err != nil {
				return err
			} else {
				slog.InfoContext(ctx, "rbac: super 角色被停用，已纠正回启用态", "role_id", super.ID)
				changed = true
			}
		}
	}

	// 入口账号绑定：先在账号模块确认该账号持有 super 角色（不满足不绑定并告警）
	bound, err := bindEntryUser(ctx, bindDAO, opts.SuperUserID, super.ID)
	if err != nil {
		return err
	}
	changed = changed || bound

	if changed {
		if err := core.InvalidatePermSet(ctx); err != nil {
			return err
		}
	}
	return nil
}

// bindEntryUser 入口账号绑定：账号模块持有事实闸——不满足则不绑定并告警
// （绑定只认有效绑定；绑定重建/新建返回发生标记并入纠正统计）。
func bindEntryUser(ctx context.Context, bindDAO dao.IRbacUserRole, userID, roleID uint) (bool, error) {
	has, err := account.Facade.HasAnyRole(ctx, int64(userID), core.RoleSuper)
	if err != nil {
		slog.WarnContext(ctx, "rbac: 入口账号持有事实查询失败，跳过 super 绑定",
			"user_id", userID, "err", err.Error())
		return false, nil
	}
	if !has {
		slog.WarnContext(ctx, "rbac: 入口账号未持有 super 角色，跳过绑定（检查账号模块的角色持有）",
			"user_id", userID)
		return false, nil
	}
	created, err := bindDAO.BindFirstOrCreate(ctx, userID, roleID)
	if err != nil {
		return false, err
	}
	if created {
		slog.InfoContext(ctx, "rbac: 入口账号 super 绑定已重建", "user_id", userID, "role_id", roleID)
	}
	return created, nil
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
