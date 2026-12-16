package roles

import (
	"context"
	"log/slog"
	"strconv"

	"server-api/modules/rbac/internal/dao"
	sharedaudit "server-api/shared/audit"
)

// 角色域领域审计的对象类型与动作名：消费侧（audit 模块落库）不校验取值、
// 仅要求非空，检索按 (ObjectType, ObjectID) 组合——两侧的取值约定在此对拍。
// 角色 CRUD 与角色授权替换的对象是角色（object_type=role）；用户-角色替换与
// 用户直授替换的对象是被调整授权的用户（object_type=user，object_id=目标
// 用户 id）——按角色检索不混入用户分配事件，按用户检索聚合其全部授权变更。
const (
	objTypeRole = "role"
	objTypeUser = "user"

	actionRoleCreate                 = "create"
	actionRoleModify                 = "modify"
	actionRoleDelete                 = "delete"
	actionRoleReplaceAuthorization   = "replace_authorization"
	actionRoleReplaceUserRoles       = "replace_user_roles"
	actionRoleReplaceUserPermissions = "replace_user_permissions"
)

// emitAudit 发出角色域写操作的领域审计事件：经平台契约 EmitChange 发往领域
// 审计 topic，由 audit 模块消费者落库；审计关闭时平台侧直接丢弃（业务侧零
// 负担）。
//
// before/after 为对象前后状态快照——nil 编码为 JSON null（「未知/无变更」
// 语义，与空集 [] 的「无绑定」语义区分）；快照统一用响应实体与 id 集同类
// 形状，均无敏感字段。发送失败记 Warn 不上抛：审计对业务写入是非致命的，
// 不影响已完成的写操作（不回滚不重试）。
func emitAudit(ctx context.Context, objectType string, id uint, action string, before, after any) {
	if err := sharedaudit.EmitChange(ctx, objectType, strconv.FormatUint(uint64(id), 10), action, before, after); err != nil {
		slog.WarnContext(ctx, "emit role domain audit event failed",
			"object_type", objectType, "object_id", id, "action_type", action, "err", err)
	}
}

// authorizationSnapshot 角色授权现状快照（审计用）：{menuIds, permissionIds}
// 同形（各升序、空集为空数组非 null）。读失败按未知记录（落 nil 快照）——
// 审计快照读不阻塞已放行的写操作。
func authorizationSnapshot(ctx context.Context, roleID uint) *AuthorizationSnapshot {
	snap, err := dao.NewRoleAuthorization().AuthorizationOfRole(ctx, roleID)
	if err != nil {
		slog.WarnContext(ctx, "read role authorization snapshot for audit failed",
			"role_id", roleID, "err", err)
		return nil
	}
	menuIDs, permissionIDs := snap.MenuIDs, snap.PermissionIDs
	if menuIDs == nil {
		menuIDs = []uint{}
	}
	if permissionIDs == nil {
		permissionIDs = []uint{}
	}
	return &AuthorizationSnapshot{MenuIDs: menuIDs, PermissionIDs: permissionIDs}
}

// userRolesSnapshot 用户当前绑定角色 id 集快照（审计用）：{roleIds} 同形
// （升序、空集为空数组非 null）。读失败按未知记录（落 nil 快照）。
func userRolesSnapshot(ctx context.Context, userID uint) *ReplaceUserRolesRequest {
	ids, err := dao.NewRbacUserRole().RoleIDsOfUser(ctx, userID)
	if err != nil {
		slog.WarnContext(ctx, "read user role ids snapshot for audit failed",
			"user_id", userID, "err", err)
		return nil
	}
	if ids == nil {
		ids = []uint{}
	}
	return &ReplaceUserRolesRequest{RoleIDs: ids}
}

// userPermissionsSnapshot 用户当前直授权限点 id 集快照（审计用）：
// {permissionIds} 同形（升序、空集为空数组非 null）。读失败按未知记录
// （落 nil 快照）。
func userPermissionsSnapshot(ctx context.Context, userID uint) *ReplaceUserPermissionsRequest {
	ids, err := dao.NewRbacUserPermission().PermissionIDsOfUser(ctx, userID)
	if err != nil {
		slog.WarnContext(ctx, "read user permission ids snapshot for audit failed",
			"user_id", userID, "err", err)
		return nil
	}
	if ids == nil {
		ids = []uint{}
	}
	return &ReplaceUserPermissionsRequest{PermissionIDs: ids}
}
