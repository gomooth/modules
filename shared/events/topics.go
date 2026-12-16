// Package events 跨模块事件 topic 的中立契约：topic 名是发送方（shared/audit.Emit）
// 与消费方（audit 模块消费者）之间的唯一约定——双方只向下依赖本包，互不 import
// （单向对外暴露才走 facade 根包；双向消费的跨模块数据契约归 shared）。
package events

// TopicAuditDomain 领域审计事件 topic（写操作的操作者、对象与前后状态）。
const TopicAuditDomain = "audit.domain"

// NOTE: 新事件 topic 加在此处之前
