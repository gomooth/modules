package dao

import (
	"context"

	"github.com/gomooth/xerror"

	"server-api/internal/global"
	"server-api/modules/audit/internal/model"
)

// IDomainAuditLog 领域审计日志数据访问（连接经 DBName() 每调用获取）。
// 写入失败一律返回错误：消费侧据此把失败交给平台重试与失败落库——领域审计
// 事件不得静默丢失（与 HTTP 采集异步 writer 的丢批语义相反：MQ 路径有重试兜底）。
type IDomainAuditLog interface {
	// Create 写入一条领域审计日志（连接不可达或写入失败返回错误）。
	Create(ctx context.Context, row *model.DomainAuditLog) error
}

// domainAuditLog IDomainAuditLog 实现（工厂模式：公开接口、私有实现）。
type domainAuditLog struct{}

// NewDomainAuditLog 构造领域审计日志 DAO。
func NewDomainAuditLog() IDomainAuditLog {
	return &domainAuditLog{}
}

// Create 写入一条领域审计日志（ID 与时间戳由 gorm 回填；row.CreatedAt 非零时保留
// 调用方给定的时刻——事件发生时刻优先于落库时刻）。
func (d *domainAuditLog) Create(ctx context.Context, row *model.DomainAuditLog) error {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return xerror.Wrap(err, "audit domain log: get database failed")
	}
	if err := db.WithContext(ctx).Create(row).Error; err != nil {
		return xerror.Wrap(err, "audit domain log create failed")
	}
	return nil
}
