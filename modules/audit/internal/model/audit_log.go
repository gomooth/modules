package model

import (
	"time"

	"gorm.io/gorm"
)

// AuditLog 管理端操作审计日志（表 audit_logs，DDL 权威：迁移读同一份模型）。
// 显式声明 ID/CreatedAt/UpdatedAt/DeletedAt 四字段而非嵌 gorm.Model——
// CreatedAt 才能单独打索引（时间范围查询）；索引一律 gorm 自动命名
// （sqlite 索引名为库级全局，禁显式命名）；迁移禁建外键。
type AuditLog struct {
	ID         uint `gorm:"primaryKey"`
	Port       string
	UserID     uint `gorm:"index"`
	Account    string
	Role       string
	Method     string
	Route      string `gorm:"size:191;index"`
	Status     int
	LatencyMs  int64
	IP         string
	UA         string `gorm:"size:256"`
	TraceID    string
	BodyDigest string    `gorm:"size:512"`
	CreatedAt  time.Time `gorm:"index"`
	UpdatedAt  time.Time
	DeletedAt  gorm.DeletedAt `gorm:"index"`
}
