package dao

import (
	"context"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"

	"server-api/internal/database"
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
	// 入参切片会被就地改写：ID 回填之外，全部文本列剔除 NUL 字节，account/route/ua/body_digest
	// 清洗为合法 UTF-8，且定长列 route/ua/body_digest 按列长截断。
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

// Save 批量写入（Create 忽略零值 ID；CreatedAt 由 gorm 自动填充）。入参切片会被就地改写：
// ID 回填之外，全部文本列剔除 NUL 字节，account/route/ua/body_digest 清洗为合法 UTF-8，
// 且定长列 route/ua/body_digest 按列长截断。
func (a *auditLog) Save(ctx context.Context, entries []model.AuditLog) error {
	if len(entries) == 0 {
		return nil
	}
	sanitizeEntries(entries)
	db, err := a.conn()
	if err != nil {
		return nil // 连接不可达静默（丢批路径，错误日志归调用方）
	}
	return db.WithContext(ctx).Create(&entries).Error
}

// List 分页查询（UserID/Route 精确过滤 + created_at 时间区间；EndExclusive 时
// 上界开边界——date-only end 的次日零点形态，亚秒行也命中）。时间参数经
// database.TimeArg 做方言适配（sqlite 形态按本地偏移文本同构比较）。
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
			q = q.Where("created_at >= ?", database.TimeArg(q, *f.Start))
		}
		if f.End != nil {
			if f.EndExclusive {
				q = q.Where("created_at < ?", database.TimeArg(q, *f.End))
			} else {
				q = q.Where("created_at <= ?", database.TimeArg(q, *f.End))
			}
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
