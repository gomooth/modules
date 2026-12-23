package dao

import (
	"context"

	"github.com/gomooth/xerror"
	"gorm.io/gorm"

	"server-api/internal/database"
	"server-api/internal/global"
	"server-api/modules/audit/internal/filter"
	"server-api/modules/audit/internal/model"
)

// IDomainAuditLog 领域审计日志数据访问（连接经 DBName() 每调用获取）。
// 写入失败一律返回错误：消费侧据此把失败交给平台重试与失败落库——领域审计
// 事件不得静默丢失（与 HTTP 采集异步 writer 的丢批语义相反：MQ 路径有重试兜底）。
// 查询面连接不可达同样报错（不以空结果掩盖连接故障）。
// 行经 MQ JSON 往返（time.Time 编码走墙钟字段），落库无单调钟尾缀，时间四算子
// 对同刻精确；行偏移随发送方进程时区（JSON RFC3339 带偏移 → 驱动按值自身偏移
// 落盘）。
type IDomainAuditLog interface {
	// Create 写入一条领域审计日志（连接不可达或写入失败返回错误）。
	Create(ctx context.Context, row *model.DomainAuditLog) error
	// —— 查询面：领域审计检索/导出 ——
	// List 分页查询（id 降序：最新在前；软删除行自动排除；total 为过滤条件命中
	// 的总行数；连接不可达报错）。
	List(ctx context.Context, f filter.DomainAuditLog, offset, limit int) ([]model.DomainAuditLog, int64, error)
	// Count 统计过滤条件命中的总行数（与 List 的 total 同口径）。
	Count(ctx context.Context, f filter.DomainAuditLog) (int64, error)
	// ListBatch 游标批量取（id 降序；maxID > 0 时只取 id < maxID——按页内末行
	// ID 推进即不重不漏翻完，导出免深分页 offset）。
	ListBatch(ctx context.Context, f filter.DomainAuditLog, maxID uint, limit int) ([]model.DomainAuditLog, error)
	// Facets 收集对象类型与动作类型的取值词表（非空去重升序——检索面下拉项；
	// 空表返回空切片而非 nil）。
	Facets(ctx context.Context) (objectTypes []string, actionTypes []string, err error)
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

// buildDomainAuditLogFilter 过滤条件拼接（零值不筛选；时间为闭区间、EndExclusive
// 为真时 End 开边界；账号模糊经 EscapeLike 转义按字面匹配；时间参数经 TimeArg
// 与 sqlite 落盘形态对齐）。
func buildDomainAuditLogFilter(f filter.DomainAuditLog, db *gorm.DB) *gorm.DB {
	if len(f.ObjectType) > 0 {
		db = db.Where("object_type = ?", f.ObjectType)
	}
	if len(f.ObjectID) > 0 {
		db = db.Where("object_id = ?", f.ObjectID)
	}
	if len(f.ActionType) > 0 {
		db = db.Where("action_type = ?", f.ActionType)
	}
	if f.ActorID > 0 {
		db = db.Where("actor_id = ?", f.ActorID)
	}
	if len(f.AccountLike) > 0 {
		db = db.Where("account LIKE ? "+database.LikeEscapeClause, "%"+database.EscapeLike(f.AccountLike)+"%")
	}
	if f.Start != nil {
		db = db.Where("created_at >= ?", database.TimeArg(db, *f.Start))
	}
	if f.End != nil {
		if f.EndExclusive {
			db = db.Where("created_at < ?", database.TimeArg(db, *f.End))
		} else {
			db = db.Where("created_at <= ?", database.TimeArg(db, *f.End))
		}
	}
	return db
}

// List 分页查询（id 降序，新事件在前；连接不可达报错——查询面把连接故障包装
// 业务码上报，不以空列表掩盖）。
func (d *domainAuditLog) List(ctx context.Context, f filter.DomainAuditLog, offset, limit int) ([]model.DomainAuditLog, int64, error) {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return nil, 0, xerror.Wrap(err, "audit domain log: get database failed")
	}
	q := buildDomainAuditLogFilter(f, db.WithContext(ctx).Model(&model.DomainAuditLog{}))

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, xerror.Wrap(err, "audit domain log list count failed")
	}
	var rows []model.DomainAuditLog
	if err := q.Order("id DESC").Offset(offset).Limit(limit).Find(&rows).Error; err != nil {
		return nil, 0, xerror.Wrap(err, "audit domain log list failed")
	}
	return rows, total, nil
}

// Count 统计过滤条件命中的总行数（与 List 的 total 同口径；连接不可达报错）。
func (d *domainAuditLog) Count(ctx context.Context, f filter.DomainAuditLog) (int64, error) {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return 0, xerror.Wrap(err, "audit domain log: get database failed")
	}
	var total int64
	if err := buildDomainAuditLogFilter(f, db.WithContext(ctx).Model(&model.DomainAuditLog{})).
		Count(&total).Error; err != nil {
		return 0, xerror.Wrap(err, "audit domain log count failed")
	}
	return total, nil
}

// ListBatch 游标批量取（id 降序；maxID > 0 时只取 id < maxID；连接不可达报错）。
func (d *domainAuditLog) ListBatch(ctx context.Context, f filter.DomainAuditLog, maxID uint, limit int) ([]model.DomainAuditLog, error) {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return nil, xerror.Wrap(err, "audit domain log: get database failed")
	}
	q := buildDomainAuditLogFilter(f, db.WithContext(ctx).Model(&model.DomainAuditLog{}))
	if maxID > 0 {
		q = q.Where("id < ?", maxID)
	}
	var rows []model.DomainAuditLog
	if err := q.Order("id DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, xerror.Wrap(err, "audit domain log list batch failed")
	}
	return rows, nil
}

// Facets 收集对象类型与动作类型的取值词表（非空去重升序；空表返回空切片非 nil
// ——检索面直接出 JSON；连接不可达报错）。
func (d *domainAuditLog) Facets(ctx context.Context) (objectTypes []string, actionTypes []string, err error) {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return nil, nil, xerror.Wrap(err, "audit domain log: get database failed")
	}
	if objectTypes, err = distinctNonEmpty(db.WithContext(ctx).Model(&model.DomainAuditLog{}), "object_type"); err != nil {
		return nil, nil, err
	}
	if actionTypes, err = distinctNonEmpty(db.WithContext(ctx).Model(&model.DomainAuditLog{}), "action_type"); err != nil {
		return nil, nil, err
	}
	return objectTypes, actionTypes, nil
}

// distinctNonEmpty 单列去重取值（非空、升序）——facet 词表；软删除行自动排除。
// 预置空切片：无命中行时返回空切片而非 nil（JSON 序列化为 `[]`）。
func distinctNonEmpty(q *gorm.DB, column string) ([]string, error) {
	vals := make([]string, 0, 8)
	if err := q.Where(column+" <> ''").Distinct(column).Order(column+" ASC").
		Pluck(column, &vals).Error; err != nil {
		return nil, xerror.Wrap(err, "audit domain log facets failed")
	}
	return vals, nil
}
