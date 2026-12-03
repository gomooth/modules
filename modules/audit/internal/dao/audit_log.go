package dao

import (
	"context"

	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/audit/internal/filter"
	"server-api/modules/audit/internal/model"
)

// IAuditLog 审计日志数据访问（连接经 DBName() 每调用获取——异步 writer
// 攒批落库与查询面共用；连接不可达语义分工：Save 静默 nil——writer 丢批
// 路径不 panic 不反压，运维证据由其取连接预检日志承担；List 返回错误——
// 查询面把连接故障包装 ecode.ErrorHandleFailed 上报，不以 200 空列表掩盖）。
type IAuditLog interface {
	// Save 批量写入审计日志（异步 writer 攒批后调用；连接不可达或空批次静默 nil）。
	Save(ctx context.Context, entries []model.AuditLog) error
	// List 分页列出审计日志（ID 倒序：最新在前；软删除行自动排除；连接不可达报错）。
	List(ctx context.Context, f filter.AuditLog, offset, limit int) ([]model.AuditLog, int64, error)
}

// auditLog IAuditLog 实现（工厂模式：公开接口、私有实现）。
type auditLog struct{}

// NewAuditLog 构造审计日志 DAO。
func NewAuditLog() IAuditLog {
	return &auditLog{}
}

func (a *auditLog) conn() (*gorm.DB, error) {
	return global.Database().Get(DBName())
}

// Save 批量写入（Create 忽略零值 ID；CreatedAt 由 gorm 自动填充）。
func (a *auditLog) Save(ctx context.Context, entries []model.AuditLog) error {
	if len(entries) == 0 {
		return nil
	}
	db, err := a.conn()
	if err != nil {
		return nil // 连接不可达静默（丢批路径，错误日志归调用方）
	}
	return db.WithContext(ctx).Create(&entries).Error
}

// List 分页查询（UserID/Route 精确过滤 + created_at 闭区间）。
func (a *auditLog) List(ctx context.Context, f filter.AuditLog, offset, limit int) ([]model.AuditLog, int64, error) {
	db, err := a.conn()
	if err != nil {
		return nil, 0, err // 查询面语义：连接故障上报（service 包装 ecode.ErrorHandleFailed）
	}

	build := func(q *gorm.DB) *gorm.DB {
		q = q.Model(&model.AuditLog{})
		if f.UserID > 0 {
			q = q.Where("user_id = ?", f.UserID)
		}
		if len(f.Route) > 0 {
			q = q.Where("route = ?", f.Route)
		}
		if f.Start != nil {
			q = q.Where("created_at >= ?", *f.Start)
		}
		if f.End != nil {
			q = q.Where("created_at <= ?", *f.End)
		}
		return q
	}

	var total int64
	if err := build(db.WithContext(ctx)).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.AuditLog
	if err := build(db.WithContext(ctx)).
		Order("id DESC").
		Offset(offset).Limit(limit).
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}
