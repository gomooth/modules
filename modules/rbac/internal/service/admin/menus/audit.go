package menus

import (
	"context"
	"log/slog"
	"strconv"

	sharedaudit "server-api/shared/audit"
)

// 菜单域领域审计的对象类型与动作名：消费侧（audit 模块落库）不校验取值、
// 仅要求非空，检索按 (ObjectType, ObjectID) 组合——两侧的取值约定在此对拍。
// 菜单 CRUD 的对象是菜单（object_type=menu，object_id=菜单 id）；角色名下的
// 菜单绑定变更由角色域授权合并替换以角色为对象落事件，不在此重复发。
const (
	objTypeMenu = "menu"

	actionMenuCreate = "create"
	actionMenuModify = "modify"
	actionMenuDelete = "delete"
)

// emitAudit 发出菜单写操作的领域审计事件：经平台契约 EmitChange 发往领域审计
// topic，由 audit 模块消费者落库；审计关闭时平台侧直接丢弃（业务侧零负担）。
//
// before/after 为对象前后状态快照——nil 编码为 JSON null（「未知/无变更」
// 语义）；快照统一用响应实体，无敏感字段。发送失败记 Warn 不上抛：审计对
// 业务写入是非致命的，不影响已完成的写操作（不回滚不重试）。
func emitAudit(ctx context.Context, objectType string, id uint, action string, before, after any) {
	if err := sharedaudit.EmitChange(ctx, objectType, strconv.FormatUint(uint64(id), 10), action, before, after); err != nil {
		slog.WarnContext(ctx, "emit menu domain audit event failed",
			"object_type", objectType, "object_id", id, "action_type", action, "err", err)
	}
}
