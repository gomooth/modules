package rbac

import (
	"context"
	"log/slog"

	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/internal/registry"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
)

// newAdminRoleHook 管理端默认角色钩子（registry.RegisterAdminRoleHook 注入位；
// account 的超管判定/自动建号链路消费——未登记时调用方走出厂默认，登记即接管、
// 卸载本模块自动回退）。契约仅 IsSuper 必填，本实现四函数齐备（提供即启用
// 对应能力）。契约同 registry.AdminRoleHook：查库失败返回 error、不 panic、
// 不拖慢登录链路（读写均为单行主键/唯一键操作）。
func newAdminRoleHook() registry.AdminRoleHook {
	return registry.AdminRoleHook{
		IsSuper:               isSuperHolder,
		CheckDefaultRole:      checkDefaultRole,
		BindRole:              bindRole,
		FallbackDefaultRoleID: fallbackDefaultRoleID,
	}
}

// isSuperHolder 用户是否持有 super 角色（保留名，全权语义）：直查库不走缓存——
// 账号侧已自行缓存，钩子必须是权威读（缓存快照不得放大为超管判定）。
func isSuperHolder(ctx context.Context, userID uint) (bool, error) {
	roles, err := dao.NewRole().RolesOfUser(ctx, userID)
	if err != nil {
		return false, err
	}
	for _, r := range roles {
		if r.Title == core.RoleSuper {
			return true, nil
		}
	}
	return false, nil
}

// checkDefaultRole roleID 可否作为自动建号的默认角色：存在、启用且非 super
// 保留角色。角色不存在（含软删）折叠为 (false, nil)——默认角色配置失效不
// 阻塞建号，回退无角色形态；读库失败返回 error（调用方 fail-secure）。
func checkDefaultRole(ctx context.Context, roleID uint) (bool, error) {
	ok, _, err := defaultRoleEligibility(ctx, roleID)
	return ok, err
}

// defaultRoleEligibility 默认角色资格判定：返回可否、不可时的原因（绑定拒绝的
// 错误文案据此携带原因，调用方日志可诊断），角色不存在（含软删）按不可论、
// 不报错；读库失败返回 error。super 保留名先于启停判定——super 的排除不因
// 启停态而异。
func defaultRoleEligibility(ctx context.Context, roleID uint) (ok bool, rejectReason string, err error) {
	r, err := dao.NewRole().First(ctx, roleID)
	if err != nil {
		if xerror.IsXCode(err, xcode.DBRecordNotFound) {
			return false, "role not found", nil
		}
		return false, "", err
	}
	if r.Title == core.RoleSuper {
		return false, "role is the super reserved role", nil
	}
	if r.State != 1 {
		return false, "role disabled", nil
	}
	return true, "", nil
}

// bindRole 为用户绑定默认角色（幂等；软删绑定复活而非跳过——自助绑定要让
// 管理员此前移除的绑定重新生效）。仅可作默认角色的角色可绑——super 保留
// 角色永不经此发放（纵深防御：调用方漏检也不得把 super 发给新号）；绑定后
// 失效权限集缓存使授权立即生效。拒绝错误复用共享 Forbidden 码、不设模块词条
// （钩子错误只进调用方日志，不出响应面），文案按次携带拒绝原因（角色不存在 /
// 停用 / super 保留角色）。
func bindRole(ctx context.Context, userID, roleID uint) error {
	ok, reason, err := defaultRoleEligibility(ctx, roleID)
	if err != nil {
		return err
	}
	if !ok {
		return xerror.NewXCodef(xcode.Forbidden, "role not bindable: %s", reason)
	}
	if _, err := dao.NewRbacUserRole().BindFirstOrCreate(ctx, userID, roleID); err != nil {
		return err
	}
	return core.InvalidatePermSet(ctx)
}

// newRoleDAO 角色 DAO 构造注入缝（缺省 dao.NewRole；测试注入桩）。
var newRoleDAO = dao.NewRole

// fallbackDefaultRoleID 建号链路未指定默认角色时的兜底角色：[modules.rbac]
// default_role（角色名）。未配置折叠为 (0, nil)；角色不存在或停用同样折叠
// 但各记一条告警（点名配置键与角色名）——兜底失效不阻塞建号，也不许无踪；
// 配置为 super 保留角色同样折叠并告警：兜底角色发给每一个未指定角色的新号，
// 误配成 super 会让所有新号成为超管（纵深防御）。
func fallbackDefaultRoleID(ctx context.Context) (uint, error) {
	title := defaultRoleTitle()
	if len(title) == 0 {
		return 0, nil
	}
	r, err := newRoleDAO().FirstByTitle(ctx, title)
	if err != nil {
		if xerror.IsXCode(err, xcode.DBRecordNotFound) {
			slog.WarnContext(ctx, "rbac: default_role 指向的角色不存在，不作建号兜底（检查 [modules.rbac] default_role）",
				"role", title)
			return 0, nil
		}
		return 0, err
	}
	if r.Title == core.RoleSuper {
		slog.WarnContext(ctx, "rbac: default_role 配置为 super 保留角色，不作建号兜底（检查 [modules.rbac] default_role）",
			"role_id", r.ID)
		return 0, nil
	}
	if r.State != 1 {
		slog.WarnContext(ctx, "rbac: default_role 指向的角色已停用，不作建号兜底（检查 [modules.rbac] default_role）",
			"role", title, "role_id", r.ID)
		return 0, nil
	}
	return r.ID, nil
}
