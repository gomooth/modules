package permissions

import (
	"context"
	"log/slog"
	"strconv"

	sharedaudit "server-api/shared/audit"
)

// 权限点域领域审计的对象类型与动作名：消费侧（audit 模块落库）不校验取值、
// 仅要求非空，检索按 (ObjectType, ObjectID) 组合——两侧的取值约定在此对拍。
// 权限点编辑的对象是权限点（object_type=permission，object_id=权限点 id）；
// 同步是全局动作、无单一对象（object_id 固定 "0"，after 快照携带本次统计）。
const (
	objTypePermission = "permission"

	actionPermissionModify = "modify"
	actionPermissionSync   = "sync"
)

// syncObjectID 全局动作的审计对象 id（同步无单一对象语义）。
const syncObjectID = "0"

// emitAudit 发出权限点写操作的领域审计事件：经平台契约 EmitChange 发往领域
// 审计 topic，由 audit 模块消费者落库；审计关闭时平台侧直接丢弃（业务侧零
// 负担）。
//
// before/after 为对象前后状态快照——nil 编码为 JSON null（「未知/无变更」
// 语义）；快照统一用响应实体与统计，无敏感字段。发送失败记 Warn 不上抛：
// 审计对业务写入是非致命的，不影响已完成的写操作（不回滚不重试）。
func emitAudit(ctx context.Context, objectType, objectID, action string, before, after any) {
	if err := sharedaudit.EmitChange(ctx, objectType, objectID, action, before, after); err != nil {
		slog.WarnContext(ctx, "emit permission domain audit event failed",
			"object_type", objectType, "object_id", objectID, "action_type", action, "err", err)
	}
}

// permissionObjectID 权限点 id → 审计对象 id（十进制串）。
func permissionObjectID(id uint) string {
	return strconv.FormatUint(uint64(id), 10)
}
