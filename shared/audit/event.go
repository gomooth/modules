package audit

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/gomooth/xerror"

	"server-api/internal/config"
	"server-api/internal/mqhelper"
	sharedevents "server-api/shared/events"
)

// Event 领域审计事件：写操作的操作者、对象与前后状态（HTTP 级采集拿不到
// 「前状态」，由各模块 service 在写路径上发出），经 MQ 发往
// events.TopicAuditDomain，由 audit 模块消费者落库 domain_audit_logs。
//
//   - Actor（ActorID/Account/IP）：操作者，缺省由 Emit 从 ctx 补全
//   - RequestID：请求标识（调用方按需填写，如链路 trace id）
//   - ActionType/ObjectType/ObjectID：动作与对象，对象按 (ObjectType, ObjectID) 检索
//   - Before/After：对象前后状态快照（JSON 原文；未提供时编码为 JSON null）
//   - At：事件发生时刻，缺省由 Emit 补当前时刻
type Event struct {
	ActorID    uint            `json:"actorId"`
	Account    string          `json:"account"`
	IP         string          `json:"ip"`
	RequestID  string          `json:"requestId"`
	ActionType string          `json:"actionType"`
	ObjectType string          `json:"objectType"`
	ObjectID   string          `json:"objectId"`
	Before     json.RawMessage `json:"before"`
	After      json.RawMessage `json:"after"`
	At         time.Time       `json:"at"`
}

// Emit 发出领域审计事件：载荷为 camelCase 键的 JSON，经平台生产者发往
// events.TopicAuditDomain。
//
// 缺省补全：事件的 ActorID/Account/IP 皆为零值视为未自带操作者，从 ctx 取
// Actor 补全（显式给定的操作者原样发出，不与请求上下文拼接——避免拼出不存在
// 的主体）；At 为零值时补当前时刻。
//
// 审计门控：[server.admin.audit].enabled=false（缺省）时直接返回 nil、不发消息——
// 与落库消费者同一门控（表随迁移门控不建，发出的事件只会被消费者丢弃）。
//
// 失败语义（调用方契约）：返回 error 表示事件未能发出（生产者未配置、MQ
// 不可达等）。审计发送失败对业务写入是非致命的——调用方记一条 Warn 日志后
// 继续业务流程，不回滚不重试（本函数只返回错误、不记日志）。
func Emit(ctx context.Context, ev Event) error {
	if !auditEnabled() {
		slog.DebugContext(ctx, "audit emit: audit disabled, event dropped",
			"object_type", ev.ObjectType, "action_type", ev.ActionType)
		return nil
	}
	if ev.ActorID == 0 && ev.Account == "" && ev.IP == "" {
		if actor, ok := ActorFrom(ctx); ok {
			ev.ActorID, ev.Account, ev.IP = actor.UserID, actor.Account, actor.IP
		}
	}
	if ev.At.IsZero() {
		ev.At = time.Now()
	}

	payload, err := json.Marshal(ev)
	if err != nil {
		return xerror.Wrap(err, "audit emit: marshal event failed")
	}
	producer, err := mqhelper.GetProducer()
	if err != nil {
		return xerror.Wrap(err, "audit emit: get producer failed")
	}
	return xerror.Wrap(producer.Produce(ctx, sharedevents.TopicAuditDomain, payload), "audit emit: produce failed")
}

// EmitChange 发出对象变更类领域审计事件：以 (ObjectType, ObjectID, ActionType)
// 记一次写操作及其前后状态。before/after 为对象快照——nil 编码为 JSON null，
// 其余经 json.Marshal 落 Event.Before/After；其余字段（操作者、时刻、审计
// 门控、发送）交给 Emit，行为与直接调用 Emit 一致。
//
// 调用方契约：只传脱敏后的快照（本函数不做脱敏——口令、外部系统凭证原文、
// 令牌等须由调用方先行剔除或掩码，载荷原样落库 domain_audit_logs）。返回 error
// 表示快照不可序列化或事件未能发出：发送失败由调用方记日志，不影响已完成的
// 写操作（不回滚不重试，失败语义同 Emit）。
func EmitChange(ctx context.Context, objectType, objectID, actionType string, before, after any) error {
	// 审计关闭时直接返回：快照序列化的开销与失败都只在审计真正开启时才有意义
	if !auditEnabled() {
		return nil
	}

	ev := Event{ActionType: actionType, ObjectType: objectType, ObjectID: objectID}

	var err error
	if ev.Before, err = marshalSnapshot(before); err != nil {
		return xerror.Wrap(err, "audit emit: marshal before snapshot failed")
	}
	if ev.After, err = marshalSnapshot(after); err != nil {
		return xerror.Wrap(err, "audit emit: marshal after snapshot failed")
	}
	return Emit(ctx, ev)
}

// marshalSnapshot 对象快照序列化：nil 取 JSON null，其余 json.Marshal。
func marshalSnapshot(v any) (json.RawMessage, error) {
	if v == nil {
		return json.RawMessage("null"), nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return b, nil
}

// auditEnabled 审计启动态门控（Emit 与落库消费者同一门控）。
func auditEnabled() bool {
	return config.Current().Server.Admin.Audit.Enabled
}
