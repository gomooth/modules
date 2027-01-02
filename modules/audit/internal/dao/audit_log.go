package dao

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/framework/dbrepo"
	"github.com/gomooth/xerror"
	"gorm.io/gorm"

	"server-api/internal/database"
	"server-api/internal/global"
	"server-api/modules/audit/internal/filter"
	"server-api/modules/audit/internal/model"
)

// SECTION: 接口与工厂

// IAuditLog 审计日志数据访问（工厂构造即持有连接与 searcher；连接不可达时
// 工厂返回零值 DAO，方法内守卫）。连接不可达语义分工：Save 静默 nil——异步
// writer 攒批落库的丢批路径不 panic 不反压，运维证据由 writer 的取连接预检
// 日志承担；List 返回错误——查询面把连接故障包装 ecode.ErrorHandleFailed
// 上报，不以 200 空列表掩盖。
type IAuditLog interface {
	// Save 批量写入审计日志（异步 writer 攒批后调用；连接不可达或空批次静默 nil）。
	// 入参切片会被就地改写：ID 回填之外，全部文本列剔除 NUL 字节，account/route/ua/body_digest
	// 清洗为合法 UTF-8，且定长列 route/ua/body_digest 按列长截断。
	Save(ctx context.Context, entries []model.AuditLog) error
	// List 分页列出审计日志（id 倒序：最新在前；软删除行自动排除；连接不可达报错）。
	List(ctx context.Context, f filter.AuditLog, offset, limit int) ([]*model.AuditLog, int64, error)
}

// auditLog IAuditLog 实现（工厂模式：公开接口、私有实现；构造即持有 db 与
// searcher——原始写入走 db，列表查询走 searcher）。
type auditLog struct {
	db       *gorm.DB
	searcher dbrepo.ISearcher[model.AuditLog, filter.AuditLog]
}

// NewAuditLog 构造审计日志 DAO（连接不可达时返回零值 DAO——查询方法报错、
// Save 静默，语义见接口注释）。
func NewAuditLog() IAuditLog {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return &auditLog{}
	}
	result := &auditLog{db: db}
	searcher, err := dbrepo.NewSearcher[model.AuditLog, filter.AuditLog](db,
		dbrepo.WithFilterTransfer[model.AuditLog, filter.AuditLog](result.buildFilter),
		dbrepo.WithSortMapping[model.AuditLog, filter.AuditLog](result.getSortMapping()),
	)
	if err != nil {
		return &auditLog{}
	}
	result.searcher = searcher
	return result
}

// SECTION: 查询面（searcher）

// buildFilter 过滤条件拼接（零值不筛选；时间为闭区间、EndExclusive 为真时
// End 开边界——date-only end 的次日零点形态，亚秒行也命中）。时间参数经
// database.TimeArg 做方言适配（sqlite 形态按本地偏移文本同构比较）。
func (a *auditLog) buildFilter(f *filter.AuditLog, db *gorm.DB) *gorm.DB {
	if f.UserID > 0 {
		db = db.Where("user_id = ?", f.UserID)
	}
	if len(f.Route) > 0 {
		db = db.Where("route = ?", f.Route)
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
func (a *auditLog) getSortMapping() *dbquery.SortMapping {
	return dbquery.NewSortMapping(
		dbquery.WithSortFields("id"),
		dbquery.WithDefaultSort("id"),
	)
}

// List 分页查询（id 倒序，最新在前；连接不可达报错——查询面语义）。
func (a *auditLog) List(ctx context.Context, f filter.AuditLog, offset, limit int) ([]*model.AuditLog, int64, error) {
	if a.searcher == nil {
		return nil, 0, xerror.New("audit dao: database connection " + DBName() + " unavailable")
	}
	rows, total, err := a.searcher.Paginate(ctx, dbquery.NewQuery(f, dbquery.WithOffsetPage[filter.AuditLog](offset, limit)))
	if err != nil {
		return nil, 0, err
	}
	return rows, int64(total), nil
}

// SECTION: 写入面（原始 db：批量清洗写入，searcher 无对应件）

// Save 批量写入（Create 忽略零值 ID；CreatedAt 由 gorm 自动填充）。入参切片会被就地改写：
// ID 回填之外，全部文本列剔除 NUL 字节，account/route/ua/body_digest 清洗为合法 UTF-8，
// 且定长列 route/ua/body_digest 按列长截断。
func (a *auditLog) Save(ctx context.Context, entries []model.AuditLog) error {
	if len(entries) == 0 {
		return nil
	}
	sanitizeEntries(entries)
	if a.db == nil {
		return nil // 连接不可达静默（丢批路径，错误日志归调用方）
	}
	return a.db.WithContext(ctx).Create(&entries).Error
}

// SECTION: 清洗辅助

// 定长请求列的列长，须与模型对应字段的 size 一致（TestAuditUATruncationFollowsColumnSize、
// TestAuditRouteTruncationFollowsColumnSize、TestAuditBodyDigestTruncationFollowsColumnSize 对拍）；
// PostgreSQL 严格校验变长列长度，超长让整批落库失败。
const (
	auditUAMaxRunes     = 256 // ua 列
	auditRouteMaxRunes  = 191 // route 列
	auditDigestMaxRunes = 512 // body_digest 列
)

// sanitizeEntries 写入前就地清洗文本列：全部 string 列剔除 NUL 字节（\x00 属合法 UTF-8，
// 但 PostgreSQL 文本列拒绝 0x00 并报 22021 整批失败）；来自请求的 account、route、ua、
// body_digest 清洗非法 UTF-8 字节序列，其中定长列（route、ua、body_digest）再按列长截断。
func sanitizeEntries(entries []model.AuditLog) {
	for i := range entries {
		entries[i].Port = stripNUL(entries[i].Port)
		entries[i].Account = sanitizeText(entries[i].Account)
		entries[i].Role = stripNUL(entries[i].Role)
		entries[i].Method = stripNUL(entries[i].Method)
		entries[i].Route = clampRunes(entries[i].Route, auditRouteMaxRunes)
		entries[i].IP = stripNUL(entries[i].IP)
		entries[i].UA = clampRunes(entries[i].UA, auditUAMaxRunes)
		entries[i].TraceID = stripNUL(entries[i].TraceID)
		entries[i].BodyDigest = clampRunes(entries[i].BodyDigest, auditDigestMaxRunes)
	}
}

// stripNUL 剔除文本中的 NUL 字节（无 NUL 时零分配直返）。
func stripNUL(s string) string {
	if !strings.ContainsRune(s, 0) {
		return s
	}
	return strings.ReplaceAll(s, "\x00", "")
}

// sanitizeText 剔除非法 UTF-8 字节序列与 NUL 字节。
func sanitizeText(s string) string {
	return stripNUL(strings.ToValidUTF8(s, ""))
}

// clampRunes 先剔除非法 UTF-8 字节序列与 NUL 字节，再按字符（而非字节）截断到 max 个字符；
// 未超长的合法串原样返回。
func clampRunes(s string, max int) string {
	s = sanitizeText(s)
	if utf8.RuneCountInString(s) > max {
		return string([]rune(s)[:max])
	}
	return s
}
