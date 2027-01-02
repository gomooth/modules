package dao

import (
	"context"
	"strconv"

	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/framework/dbrepo"
	"github.com/gomooth/framework/pager"
	"github.com/gomooth/xerror"
	"gorm.io/gorm"

	"server-api/internal/database"
	"server-api/internal/global"
	"server-api/modules/audit/internal/filter"
	"server-api/modules/audit/internal/model"
)

// IDomainAuditLog 领域审计日志数据访问（工厂构造即持有连接与 searcher；连接
// 不可达时工厂返回零值 DAO，方法内守卫）。写入失败一律返回错误：消费侧据此
// 把失败交给平台重试与失败落库——领域审计事件不得静默丢失（与 HTTP 采集异步
// writer 的丢批语义相反：MQ 路径有重试兜底）。查询面连接不可达同样报错
// （不以空结果掩盖连接故障）。
// 行经 MQ JSON 往返（time.Time 编码走墙钟字段），落库无单调钟尾缀，时间四算子
// 对同刻精确；行偏移随发送方进程时区（JSON RFC3339 带偏移 → 驱动按值自身偏移
// 落盘）。
type IDomainAuditLog interface {
	// Create 写入一条领域审计日志（连接不可达或写入失败返回错误）。
	Create(ctx context.Context, row *model.DomainAuditLog) error

	// SECTION: 查询面：领域审计检索/导出

	// List 分页查询（id 降序：最新在前；软删除行自动排除；total 为过滤条件命中
	// 的总行数；连接不可达报错）。
	List(ctx context.Context, f filter.DomainAuditLog, offset, limit int) ([]*model.DomainAuditLog, int64, error)
	// Count 统计过滤条件命中的总行数（与 List 的 total 同口径）。
	Count(ctx context.Context, f filter.DomainAuditLog) (int64, error)
	// ListBatch 游标批量取（id 降序；maxID > 0 时只取 id < maxID——按页内末行
	// ID 推进即不重不漏翻完，导出免深分页 offset）。
	ListBatch(ctx context.Context, f filter.DomainAuditLog, maxID uint, limit int) ([]*model.DomainAuditLog, error)
	// Facets 收集对象类型与动作类型的取值词表（非空去重升序——检索面下拉项；
	// 空表返回空切片而非 nil）。
	Facets(ctx context.Context) (objectTypes []string, actionTypes []string, err error)
}

// domainAuditLog IDomainAuditLog 实现（工厂模式：公开接口、私有实现；构造即
// 持有 db 与 searcher——游标批量/分页/计数走 searcher，distinct 词表与单行
// 写入走原始 db）。
type domainAuditLog struct {
	db       *gorm.DB
	searcher dbrepo.ISearcher[model.DomainAuditLog, filter.DomainAuditLog]
}

// NewDomainAuditLog 构造领域审计日志 DAO（连接不可达时返回零值 DAO——写入与
// 查询方法都报错，语义见接口注释）。
func NewDomainAuditLog() IDomainAuditLog {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return &domainAuditLog{}
	}
	result := &domainAuditLog{db: db}
	searcher, err := dbrepo.NewSearcher[model.DomainAuditLog, filter.DomainAuditLog](db,
		dbrepo.WithFilterTransfer[model.DomainAuditLog, filter.DomainAuditLog](result.buildFilter),
		dbrepo.WithSortMapping[model.DomainAuditLog, filter.DomainAuditLog](result.getSortMapping()),
	)
	if err != nil {
		return &domainAuditLog{}
	}
	result.searcher = searcher
	return result
}

// SECTION: 写入面（原始 db：单行落库，消费侧失败上抛交平台重试）

// Create 写入一条领域审计日志（ID 与时间戳由 gorm 回填；row.CreatedAt 非零时保留
// 调用方给定的时刻——事件发生时刻优先于落库时刻）。
func (d *domainAuditLog) Create(ctx context.Context, row *model.DomainAuditLog) error {
	if d.db == nil {
		return xerror.New("audit domain log dao: database connection " + DBName() + " unavailable")
	}
	if err := d.db.WithContext(ctx).Create(row).Error; err != nil {
		return xerror.Wrap(err, "audit domain log create failed")
	}
	return nil
}

// SECTION: 查询面（searcher + distinct 词表）

// buildFilter 过滤条件拼接（零值不筛选；时间为闭区间、EndExclusive 为真时
// End 开边界；账号模糊经 EscapeLike 转义按字面匹配；时间参数经 TimeArg
// 与 sqlite 落盘形态对齐）。
func (d *domainAuditLog) buildFilter(f *filter.DomainAuditLog, db *gorm.DB) *gorm.DB {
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

// getSortMapping 排序白名单与默认排序（id DESC：最新在前——查询规格不传
// WithSorts，缺省排序由这里承载）。
func (d *domainAuditLog) getSortMapping() *dbquery.SortMapping {
	return dbquery.NewSortMapping(
		dbquery.WithSortFields("id"),
		dbquery.WithDefaultSort("id"),
	)
}

// List 分页查询（id 降序，新事件在前；连接不可达报错——查询面把连接故障包装
// 业务码上报，不以空列表掩盖）。
func (d *domainAuditLog) List(ctx context.Context, f filter.DomainAuditLog, offset, limit int) ([]*model.DomainAuditLog, int64, error) {
	if d.searcher == nil {
		return nil, 0, xerror.New("audit domain log dao: database connection " + DBName() + " unavailable")
	}
	rows, total, err := d.searcher.Paginate(ctx, dbquery.NewQuery(f, dbquery.WithOffsetPage[filter.DomainAuditLog](offset, limit)))
	if err != nil {
		return nil, 0, err
	}
	return rows, int64(total), nil
}

// Count 统计过滤条件命中的总行数（与 List 的 total 同口径；连接不可达报错）。
func (d *domainAuditLog) Count(ctx context.Context, f filter.DomainAuditLog) (int64, error) {
	if d.searcher == nil {
		return 0, xerror.New("audit domain log dao: database connection " + DBName() + " unavailable")
	}
	return d.searcher.CountBy(ctx, &f)
}

// ListBatch 游标批量取（id 降序；maxID > 0 时只取 id < maxID；连接不可达报错）。
func (d *domainAuditLog) ListBatch(ctx context.Context, f filter.DomainAuditLog, maxID uint, limit int) ([]*model.DomainAuditLog, error) {
	if d.searcher == nil {
		return nil, xerror.New("audit domain log dao: database connection " + DBName() + " unavailable")
	}
	// 首批游标必须空串（从头部开始）：maxID=0 传 "0" 会退化成 id < '0' 空结果
	cursor := ""
	if maxID > 0 {
		cursor = strconv.FormatUint(uint64(maxID), 10)
	}
	return d.searcher.List(ctx, dbquery.NewQuery(f, dbquery.WithCursorPage[filter.DomainAuditLog](
		pager.CursorPage{Value: cursor, Direction: pager.CursorBefore, Limit: limit},
		"id", map[string]string{"id": "id"},
	)))
}

// Facets 收集对象类型与动作类型的取值词表（非空去重升序；空表返回空切片非 nil
// ——检索面直接出 JSON；连接不可达报错）。
func (d *domainAuditLog) Facets(ctx context.Context) (objectTypes []string, actionTypes []string, err error) {
	if d.db == nil {
		return nil, nil, xerror.New("audit domain log dao: database connection " + DBName() + " unavailable")
	}
	if objectTypes, err = distinctNonEmpty(d.db.WithContext(ctx).Model(&model.DomainAuditLog{}), "object_type"); err != nil {
		return nil, nil, err
	}
	if actionTypes, err = distinctNonEmpty(d.db.WithContext(ctx).Model(&model.DomainAuditLog{}), "action_type"); err != nil {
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
