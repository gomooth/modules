// Package consumer audit 模块消费者面（薄：引擎无关的处理器声明）：领域审计
// 事件契约在 shared/audit（发送方各业务模块与本面共享），落库经 internal/dao，
// 引擎构造统一走平台 engines.go 注册表。
package consumer

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"

	"github.com/gomooth/mq"
	"github.com/gomooth/xerror"

	"server-api/internal/config"
	"server-api/modules/audit/internal/dao"
	"server-api/modules/audit/internal/model"
	sharedaudit "server-api/shared/audit"
)

// DomainAuditHandler 领域审计事件落库处理器（模块登记 registry.Consumer{Engine:
// "redis"}，引擎由 [consumer].engine 决定）：解码 shared/audit.Event 载荷写入
// domain_audit_logs，At 落 created_at（零值取落库时刻）；缺失的 before/after
// 快照与显式 JSON null 统一存空字符串。
//
// 失败语义：解码失败、ObjectType 或 ActionType 为空（空行无法按对象检索）、或
// 落库失败返回 error——交平台重试，耗尽后落 failed_listener（审计事件丢失必须
// 可见，不静默丢弃）。
var DomainAuditHandler mq.IHandler = mq.FuncHandler(handleDomainAudit)

func handleDomainAudit(ctx context.Context, msg mq.Message) error {
	// 审计关闭：表随迁移门控不建（migrate.go），事件在触达数据库前丢弃——
	// 功能关闭不构成消费失败（不进重试与失败落库）。enabled 每条消息读，
	// 与 HTTP 级采集同口径（热更生效）。
	if !config.Current().Server.Admin.Audit.Enabled {
		slog.WarnContext(ctx, "audit domain consumer: audit disabled, event dropped", "queue", msg.Queue)
		return nil
	}

	var ev sharedaudit.Event
	if err := json.Unmarshal(msg.Data, &ev); err != nil {
		return xerror.Wrap(err, "audit domain consumer: decode event failed")
	}

	// 空行拒绝：缺对象类型或动作类型的事件无法按 (ObjectType, ObjectID) 检索，
	// 落库只是审计噪声——按消费失败处理（重试与失败落库，丢失可见）
	if strings.TrimSpace(ev.ObjectType) == "" || strings.TrimSpace(ev.ActionType) == "" {
		return xerror.New("audit domain consumer: event object type or action type is empty")
	}

	row := model.DomainAuditLog{
		ActorID:    ev.ActorID,
		Account:    ev.Account,
		IP:         ev.IP,
		RequestID:  ev.RequestID,
		ActionType: ev.ActionType,
		ObjectType: ev.ObjectType,
		ObjectID:   ev.ObjectID,
		Before:     snapshotText(ev.Before),
		After:      snapshotText(ev.After),
		CreatedAt:  ev.At, // 零值由 gorm 取落库时刻
	}
	if err := dao.NewDomainAuditLog().Create(ctx, &row); err != nil {
		return xerror.Wrap(err, "audit domain consumer: store event failed")
	}
	return nil
}

// snapshotText 快照归一：缺失的快照（json.RawMessage 零值，载荷里即 JSON null）与
// 显式 null 在库里是同一形态——统一存空字符串，不把字面量 null 当作状态快照；
// 有内容的快照原样保存（JSON 原文）。
func snapshotText(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	return string(raw)
}
