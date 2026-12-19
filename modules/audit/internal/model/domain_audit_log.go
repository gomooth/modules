package model

import (
	"time"

	"gorm.io/gorm"
)

// DomainAuditLog 领域审计日志（表 domain_audit_logs，DDL 权威：迁移读同一份模型）。
// 记录写操作的操作者、对象与前后状态（事件契约见 shared/audit.Event）；经 MQ
// 由模块消费者落库，行只增不改。显式声明 ID/CreatedAt/UpdatedAt/DeletedAt 四字段
// 而非嵌 gorm.Model；单列索引 gorm 自动命名，对象组合索引以 tag 分组名 idx_da_object
// 命名（sqlite 索引名为库级全局，不得与其他表撞名）；迁移禁建外键。
type DomainAuditLog struct {
	ID uint `gorm:"primaryKey"`
	// 操作者（id 软引用 users，不建外键）
	ActorID uint `gorm:"index"`
	Account string
	IP      string
	// RequestID 请求标识（调用方填写，如链路 trace id）
	RequestID  string
	ActionType string
	// 对象：按 (ObjectType, ObjectID) 组合索引检索一个对象的全部变更。索引列
	// 钉 size:64——varchar(256)×2 在 utf8mb4 下 2048 字节，超过 MySQL 767 字节
	// 索引列上限（Error 1709）；对象类型/ID 为短标识符，64 字符足够
	ObjectType string `gorm:"index:idx_da_object;size:64"`
	ObjectID   string `gorm:"index:idx_da_object;size:64"`
	// Before/After 对象前后状态快照（JSON 原文）。快照大小不可预估，列为不限长的
	// text：显式声明 type 而非只去掉 size——连接层给 MySQL 设了 DefaultStringSize，
	// 不带 size 的 string 会落成 varchar(256)；定长列会让超限的审计行整条写不进去
	Before    string    `gorm:"type:text"`
	After     string    `gorm:"type:text"`
	CreatedAt time.Time `gorm:"index"` // 时间范围检索走索引
	UpdatedAt time.Time
	DeletedAt gorm.DeletedAt `gorm:"index"`
}
