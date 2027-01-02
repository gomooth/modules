package dao_test

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm/schema"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/modules/audit/internal/dao"
	"server-api/modules/audit/internal/filter"
	"server-api/modules/audit/internal/model"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// 本用例族的数据隔离：UserID 取 9100xx 段（共享 MySQL 库的其他测试不会撞），
// 路由前缀 audit-t* 用后即清（含失败运行残留）。
const (
	auditTestUserID1 uint = 910001
	auditTestUserID2 uint = 910002
)

// TestSaveAndListAudits 批量写入 + Filter 过滤 + 分页（offset/limit/total）。
func TestSaveAndListAudits(t *testing.T) {
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	require.NoError(t, dao.SetupAuditTablesForTest())
	cleanup := func() { db.Exec("DELETE FROM audit_logs WHERE route LIKE 'audit-t%'") }
	cleanup()
	t.Cleanup(cleanup)

	ctx := context.Background()
	base := time.Now()
	require.NoError(t, dao.NewAuditLog().Save(ctx, []model.AuditLog{
		{Port: "admin", UserID: auditTestUserID1, Account: "a@t.com", Role: "super",
			Method: "POST", Route: "audit-t-a", Status: 201, LatencyMs: 12, IP: "127.0.0.1",
			UA: "ua-test/1.0", TraceID: "trace-a", BodyDigest: `{"account":"a@t.com","password":"****"}`},
		{Port: "admin", UserID: auditTestUserID2, Account: "b@t.com", Role: "super",
			Method: "GET", Route: "audit-t-b", Status: 200, LatencyMs: 3, IP: "127.0.0.1",
			UA: "ua-test/1.0", TraceID: "trace-b", BodyDigest: "page=2"},
		{Port: "admin", UserID: auditTestUserID2, Account: "b@t.com", Role: "super",
			Method: "GET", Route: "audit-t-c", Status: 404, LatencyMs: 7, IP: "127.0.0.1",
			UA: "ua-test/2.0", TraceID: "trace-c", BodyDigest: ""},
	}))

	// UserID 过滤 + 分页：total=2、limit=1 首行为 DESC 序最新（audit-t-c）
	got, total, err := dao.NewAuditLog().List(ctx, filter.AuditLog{UserID: auditTestUserID2}, 0, 1)
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	require.Len(t, got, 1)
	assert.Equal(t, "audit-t-c", got[0].Route)
	assert.Equal(t, "admin", got[0].Port)
	assert.Equal(t, auditTestUserID2, got[0].UserID)
	assert.Equal(t, "b@t.com", got[0].Account)
	assert.Equal(t, "super", got[0].Role)
	assert.Equal(t, "GET", got[0].Method)
	assert.Equal(t, 404, got[0].Status)
	assert.Equal(t, int64(7), got[0].LatencyMs)
	assert.Equal(t, "127.0.0.1", got[0].IP)
	assert.Equal(t, "ua-test/2.0", got[0].UA)
	assert.Equal(t, "trace-c", got[0].TraceID)
	assert.NotZero(t, got[0].ID)
	assert.False(t, got[0].CreatedAt.IsZero())

	// offset=1 → DESC 第 2 行
	got2, _, err := dao.NewAuditLog().List(ctx, filter.AuditLog{UserID: auditTestUserID2}, 1, 1)
	require.NoError(t, err)
	require.Len(t, got2, 1)
	assert.Equal(t, "audit-t-b", got2[0].Route)
	assert.Equal(t, "page=2", got2[0].BodyDigest)

	// Route 精确过滤
	_, totalRoute, err := dao.NewAuditLog().List(ctx, filter.AuditLog{Route: "audit-t-a"}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), totalRoute)

	// 时间范围过滤（含写入时刻 ±1min）
	start, end := base.Add(-time.Minute), base.Add(time.Minute)
	_, totalRange, err := dao.NewAuditLog().List(ctx,
		filter.AuditLog{UserID: auditTestUserID2, Start: &start, End: &end}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(2), totalRange)

	// Start 在未来 → 空
	future := base.Add(time.Hour)
	_, totalNone, err := dao.NewAuditLog().List(ctx,
		filter.AuditLog{UserID: auditTestUserID2, Start: &future}, 0, 10)
	require.NoError(t, err)
	assert.Zero(t, totalNone)
}

// TestListEndExclusiveBoundary EndExclusive 切上界算子：开边界（date-only end
// 的次日零点形态）不含上界同刻行，闭区间含；下界恒 >= 不受其影响。取整秒
// 边界值，各方言存储下 round-trip 均无损。
func TestListEndExclusiveBoundary(t *testing.T) {
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	require.NoError(t, dao.SetupAuditTablesForTest())
	cleanup := func() { db.Exec("DELETE FROM audit_logs WHERE route LIKE 'audit-t-bnd%'") }
	cleanup()
	t.Cleanup(cleanup)

	ctx := context.Background()
	dayStart := time.Date(2026, 12, 20, 0, 0, 0, 0, time.Local)
	dayEnd := time.Date(2026, 12, 21, 0, 0, 0, 0, time.Local)
	require.NoError(t, dao.NewAuditLog().Save(ctx, []model.AuditLog{
		{Port: "admin", UserID: auditTestUserID1, Route: "audit-t-bnd-in", CreatedAt: dayStart},
		{Port: "admin", UserID: auditTestUserID1, Route: "audit-t-bnd-edge", CreatedAt: dayEnd},
	}))

	end := dayEnd
	openTotal := func() int64 {
		_, total, err := dao.NewAuditLog().List(ctx,
			filter.AuditLog{UserID: auditTestUserID1, End: &end, EndExclusive: true}, 0, 10)
		require.NoError(t, err)
		return total
	}
	closedTotal := func() int64 {
		_, total, err := dao.NewAuditLog().List(ctx,
			filter.AuditLog{UserID: auditTestUserID1, End: &end, EndExclusive: false}, 0, 10)
		require.NoError(t, err)
		return total
	}

	assert.Equal(t, int64(1), openTotal(), "开边界 < 上界不含同刻行")
	assert.Equal(t, int64(2), closedTotal(), "闭区间 <= 上界含同刻行")

	// 下界恒闭边界：与开边界上界组合仍含当日首行
	start := dayStart
	_, totalSpan, err := dao.NewAuditLog().List(ctx,
		filter.AuditLog{UserID: auditTestUserID1, Start: &start, End: &end, EndExclusive: true}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), totalSpan, "下界 >= 不受 EndExclusive 影响")
}

// TestUnreachableDBSemantics 连接不可达语义分工：Save 静默 nil（异步 writer
// 丢批路径依赖——运维证据由 writer.persist 的取连接预检日志承担）；List
// 返回错误（查询面把连接故障包装为 ecode.ErrorHandleFailed 上报，不以 200 空列表掩盖）。
func TestUnreachableDBSemantics(t *testing.T) {
	cfg := config.Current()
	if cfg.Modules == nil { // 测试配置无 [modules] 段：nil map 直写 panic
		cfg.Modules = map[string]config.ModuleConfig{}
	}
	old, had := cfg.Modules["audit"]
	cfg.Modules["audit"] = config.ModuleConfig{DBConnect: "audit-ghost-conn"}
	t.Cleanup(func() {
		if had {
			cfg.Modules["audit"] = old
		} else {
			delete(cfg.Modules, "audit")
		}
	})

	assert.NoError(t, dao.NewAuditLog().Save(context.Background(), []model.AuditLog{{Route: "x"}}))
	_, _, err := dao.NewAuditLog().List(context.Background(), filter.AuditLog{}, 0, 10)
	require.Error(t, err, "查询面连接不可达应报错（不静默空结果）")
}

// TestAuditLogListOrderDesc 列表缺省排序 id DESC（最新在前）：写入序与列表序
// 严格倒置——排序经 searcher 的 SortMapping 默认排序承载（List 查询规格不传
// WithSorts，缺省 id DESC 不得静默丢失）。
func TestAuditLogListOrderDesc(t *testing.T) {
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	require.NoError(t, dao.SetupAuditTablesForTest())
	cleanup := func() { db.Exec("DELETE FROM audit_logs WHERE route LIKE 'audit-t-ord%'") }
	cleanup()
	t.Cleanup(cleanup)

	ctx := context.Background()
	require.NoError(t, dao.NewAuditLog().Save(ctx, []model.AuditLog{
		{Port: "admin", UserID: auditTestUserID1, Route: "audit-t-ord-1"},
		{Port: "admin", UserID: auditTestUserID1, Route: "audit-t-ord-2"},
		{Port: "admin", UserID: auditTestUserID1, Route: "audit-t-ord-3"},
	}))

	got, total, err := dao.NewAuditLog().List(ctx, filter.AuditLog{UserID: auditTestUserID1}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(3), total)
	require.Len(t, got, 3)
	for i := 1; i < len(got); i++ {
		assert.Greater(t, got[i-1].ID, got[i].ID, "应严格 id 倒序（最新在前）")
	}
	assert.Equal(t, []string{"audit-t-ord-3", "audit-t-ord-2", "audit-t-ord-1"},
		[]string{got[0].Route, got[1].Route, got[2].Route}, "写入序与列表序应严格倒置")
}

// TestSaveEmpty 空批次直接成功（不产生 gorm 空切片错误）。
func TestSaveEmpty(t *testing.T) {
	assert.NoError(t, dao.NewAuditLog().Save(context.Background(), nil))
}

// TestAuditSoftDeleteNotListed 软删除行不再出现在列表。
func TestAuditSoftDeleteNotListed(t *testing.T) {
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	require.NoError(t, dao.SetupAuditTablesForTest())
	cleanup := func() { db.Exec("DELETE FROM audit_logs WHERE route LIKE 'audit-t%'") }
	cleanup()
	t.Cleanup(cleanup)

	ctx := context.Background()
	require.NoError(t, dao.NewAuditLog().Save(ctx, []model.AuditLog{
		{Port: "admin", UserID: auditTestUserID1, Route: "audit-t-del"},
		{Port: "admin", UserID: auditTestUserID1, Route: "audit-t-keep"},
	}))

	_, totalBefore, err := dao.NewAuditLog().List(ctx, filter.AuditLog{UserID: auditTestUserID1}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(2), totalBefore)

	// 软删除一行（直接置 deleted_at）
	require.NoError(t, db.Exec("UPDATE audit_logs SET deleted_at = ? WHERE route = 'audit-t-del'", time.Now()).Error)

	entries, totalAfter, err := dao.NewAuditLog().List(ctx, filter.AuditLog{UserID: auditTestUserID1}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), totalAfter)
	require.Len(t, entries, 1)
	assert.Equal(t, "audit-t-keep", entries[0].Route)
}

// TestSaveTruncatesOverlongUA 批量写入时超过 256 字符的 User-Agent 按字符截断，
// 未超长的不动，整批记录均应正常落库。
func TestSaveTruncatesOverlongUA(t *testing.T) {
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	require.NoError(t, dao.SetupAuditTablesForTest())
	cleanup := func() { db.Exec("DELETE FROM audit_logs WHERE route = 'audit-t-ua'") }
	cleanup()
	t.Cleanup(cleanup)

	overlong := strings.Repeat("客", 250) + strings.Repeat("a", 50)
	require.NoError(t, dao.NewAuditLog().Save(context.Background(), []model.AuditLog{
		{Port: "admin", UserID: auditTestUserID1, Route: "audit-t-ua", UA: overlong},
		{Port: "admin", UserID: auditTestUserID1, Route: "audit-t-ua", UA: "ua-short"},
	}))

	var uas []string
	require.NoError(t, db.Model(&model.AuditLog{}).
		Where("route = ?", "audit-t-ua").
		Order("id ASC").
		Pluck("ua", &uas).Error)
	require.Len(t, uas, 2, "整批两条都应落库")
	assert.Equal(t, strings.Repeat("客", 250)+strings.Repeat("a", 6), uas[0], "超长 ua 应截到 256 个字符")
	assert.Equal(t, "ua-short", uas[1], "未超长的 ua 不动")
}

// TestAuditUATruncationFollowsColumnSize 截断长度与 AuditLog.UA 模型列长保持一致。
// 对拍以 PostgreSQL 为准（宽松 MySQL 下对常量与列长漂移不敏感）。
func TestAuditUATruncationFollowsColumnSize(t *testing.T) {
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)

	s, err := schema.Parse(&model.AuditLog{}, &sync.Map{}, db.NamingStrategy)
	require.NoError(t, err)
	field, ok := s.FieldsByDBName["ua"]
	require.True(t, ok, "AuditLog 应含 ua 列")
	size, err := strconv.Atoi(field.TagSettings["SIZE"])
	require.NoError(t, err)
	require.Positive(t, size)

	require.NoError(t, dao.SetupAuditTablesForTest())
	cleanup := func() { db.Exec("DELETE FROM audit_logs WHERE route = 'audit-t-ua-size'") }
	cleanup()
	t.Cleanup(cleanup)

	require.NoError(t, dao.NewAuditLog().Save(context.Background(), []model.AuditLog{
		{Port: "admin", UserID: auditTestUserID1, Route: "audit-t-ua-size", UA: strings.Repeat("u", size+50)},
	}))

	var ua string
	require.NoError(t, db.Model(&model.AuditLog{}).
		Where("route = ?", "audit-t-ua-size").
		Order("id DESC").Limit(1).
		Select("ua").Row().Scan(&ua))
	assert.Equal(t, size, utf8.RuneCountInString(ua), "截断后的 ua 字符数应等于模型列长")
}

// TestSaveTruncatesOverlongRoute 未匹配路由回退的原始路径不受路由模式长度约束：
// 批量写入时超过 191 个字符的路由按字符截断，未超长的不动，整批记录均应正常落库。
func TestSaveTruncatesOverlongRoute(t *testing.T) {
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	require.NoError(t, dao.SetupAuditTablesForTest())
	cleanup := func() { db.Exec("DELETE FROM audit_logs WHERE ua = 'audit-t-route-ua'") }
	cleanup()
	t.Cleanup(cleanup)

	overlong := "audit-t-route-" + strings.Repeat("路", 100) + strings.Repeat("r", 136)
	require.NoError(t, dao.NewAuditLog().Save(context.Background(), []model.AuditLog{
		{Port: "admin", UserID: auditTestUserID1, Route: overlong, UA: "audit-t-route-ua"},
		{Port: "admin", UserID: auditTestUserID1, Route: "audit-t-route-short", UA: "audit-t-route-ua"},
	}))

	var routes []string
	require.NoError(t, db.Model(&model.AuditLog{}).
		Where("ua = ?", "audit-t-route-ua").
		Order("id ASC").
		Pluck("route", &routes).Error)
	require.Len(t, routes, 2, "整批两条都应落库")
	assert.Equal(t, "audit-t-route-"+strings.Repeat("路", 100)+strings.Repeat("r", 77), routes[0], "超长路由应截到 191 个字符")
	assert.Equal(t, "audit-t-route-short", routes[1], "未超长的路由不动")
}

// TestAuditRouteTruncationFollowsColumnSize 路由截断长度与 AuditLog.Route 模型列长保持一致。
// 对拍以 PostgreSQL 为准（宽松 MySQL 下对常量与列长漂移不敏感）。
func TestAuditRouteTruncationFollowsColumnSize(t *testing.T) {
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)

	s, err := schema.Parse(&model.AuditLog{}, &sync.Map{}, db.NamingStrategy)
	require.NoError(t, err)
	field, ok := s.FieldsByDBName["route"]
	require.True(t, ok, "AuditLog 应含 route 列")
	size, err := strconv.Atoi(field.TagSettings["SIZE"])
	require.NoError(t, err)
	require.Positive(t, size)

	require.NoError(t, dao.SetupAuditTablesForTest())
	cleanup := func() { db.Exec("DELETE FROM audit_logs WHERE ua = 'audit-t-route-size-ua'") }
	cleanup()
	t.Cleanup(cleanup)

	require.NoError(t, dao.NewAuditLog().Save(context.Background(), []model.AuditLog{
		{Port: "admin", UserID: auditTestUserID1, Route: strings.Repeat("r", size+50), UA: "audit-t-route-size-ua"},
	}))

	var route string
	require.NoError(t, db.Model(&model.AuditLog{}).
		Where("ua = ?", "audit-t-route-size-ua").
		Order("id DESC").Limit(1).
		Select("route").Row().Scan(&route))
	assert.Equal(t, size, utf8.RuneCountInString(route), "截断后的路由字符数应等于模型列长")
}

// TestAuditBodyDigestTruncationFollowsColumnSize 摘要截断长度与 AuditLog.BodyDigest 模型列长保持一致。
// 对拍以 PostgreSQL 为准（宽松 MySQL 下对常量与列长漂移不敏感）。
func TestAuditBodyDigestTruncationFollowsColumnSize(t *testing.T) {
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)

	s, err := schema.Parse(&model.AuditLog{}, &sync.Map{}, db.NamingStrategy)
	require.NoError(t, err)
	field, ok := s.FieldsByDBName["body_digest"]
	require.True(t, ok, "AuditLog 应含 body_digest 列")
	size, err := strconv.Atoi(field.TagSettings["SIZE"])
	require.NoError(t, err)
	require.Positive(t, size)

	require.NoError(t, dao.SetupAuditTablesForTest())
	cleanup := func() { db.Exec("DELETE FROM audit_logs WHERE route = 'audit-t-digest-size'") }
	cleanup()
	t.Cleanup(cleanup)

	require.NoError(t, dao.NewAuditLog().Save(context.Background(), []model.AuditLog{
		{Port: "admin", UserID: auditTestUserID1, Route: "audit-t-digest-size", BodyDigest: strings.Repeat("d", size+50)},
	}))

	var digest string
	require.NoError(t, db.Model(&model.AuditLog{}).
		Where("route = ?", "audit-t-digest-size").
		Order("id DESC").Limit(1).
		Select("body_digest").Row().Scan(&digest))
	assert.Equal(t, size, utf8.RuneCountInString(digest), "截断后的摘要字符数应等于模型列长")
}

// TestSaveSanitizesInvalidUTF8 请求头、路径与摘要的字节不保证是合法 UTF-8：批量写入前把
// route、ua、body_digest 清洗为合法 UTF-8（非法字节序列剔除），超长判定在清洗之后。
func TestSaveSanitizesInvalidUTF8(t *testing.T) {
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	require.NoError(t, dao.SetupAuditTablesForTest())
	cleanup := func() { db.Exec("DELETE FROM audit_logs WHERE route LIKE 'audit-t-utf8%'") }
	cleanup()
	t.Cleanup(cleanup)

	require.NoError(t, dao.NewAuditLog().Save(context.Background(), []model.AuditLog{
		{Port: "admin", UserID: auditTestUserID1, Route: "audit-t-utf8-\xff\xfe-route", UA: "audit-t-utf8-\xff\xfe-ua", BodyDigest: "q=\xff&k=v"},
		{Port: "admin", UserID: auditTestUserID1, Route: "audit-t-utf8-order", UA: strings.Repeat("客", 255) + "\xff" + "ab"},
	}))

	var rows []model.AuditLog
	require.NoError(t, db.Model(&model.AuditLog{}).
		Where("route LIKE ?", "audit-t-utf8%").
		Order("id ASC").
		Select("id", "route", "ua", "body_digest").Find(&rows).Error)
	require.Len(t, rows, 2, "整批两条都应落库")
	assert.Equal(t, "audit-t-utf8--route", rows[0].Route, "路由中的非法字节序列应被剔除")
	assert.Equal(t, "audit-t-utf8--ua", rows[0].UA, "ua 中的非法字节序列应被剔除")
	assert.Equal(t, "q=&k=v", rows[0].BodyDigest, "摘要中的非法字节序列应被剔除")
	assert.Equal(t, strings.Repeat("客", 255)+"a", rows[1].UA, "超长判定应在清洗之后（非法字节不计入列长）")
}

// TestSaveStripsNULBytes NUL 字节（\x00）属合法 UTF-8，PostgreSQL 文本列拒绝 0x00（22021）导致整批丢弃：
// Save 入口对全部文本列剔除 \x00，并对 account 同样清洗非法 UTF-8；定长列截断在清洗之后。
func TestSaveStripsNULBytes(t *testing.T) {
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	require.NoError(t, dao.SetupAuditTablesForTest())
	cleanup := func() { db.Exec("DELETE FROM audit_logs WHERE route LIKE 'audit-t-nul%'") }
	cleanup()
	t.Cleanup(cleanup)

	require.NoError(t, dao.NewAuditLog().Save(context.Background(), []model.AuditLog{
		{
			Port:       "ad\x00min",
			UserID:     auditTestUserID1,
			Account:    "a\x00b\xff@t.com",
			Role:       "su\x00per",
			Method:     "PO\x00ST",
			Route:      "audit-t-nul-\x00-route",
			IP:         "127.0\x00.0.1",
			UA:         "ua\x00/1.0",
			TraceID:    "tr\x00ace",
			BodyDigest: `{"account":"a` + "\x00" + `b"}`,
		},
		{
			Port:   "admin",
			UserID: auditTestUserID1,
			Route:  "audit-t-nul-order",
			UA:     strings.Repeat("客", 255) + "\x00" + "ab",
		},
	}))

	var rows []model.AuditLog
	require.NoError(t, db.Model(&model.AuditLog{}).
		Where("route LIKE ?", "audit-t-nul%").
		Order("id ASC").
		Find(&rows).Error)
	require.Len(t, rows, 2, "整批两条都应落库")
	assert.Equal(t, "admin", rows[0].Port)
	assert.Equal(t, "ab@t.com", rows[0].Account)
	assert.Equal(t, "super", rows[0].Role)
	assert.Equal(t, "POST", rows[0].Method)
	assert.Equal(t, "audit-t-nul--route", rows[0].Route)
	assert.Equal(t, "127.0.0.1", rows[0].IP)
	assert.Equal(t, "ua/1.0", rows[0].UA)
	assert.Equal(t, "trace", rows[0].TraceID)
	assert.Equal(t, `{"account":"ab"}`, rows[0].BodyDigest)
	assert.Equal(t, strings.Repeat("客", 255)+"a", rows[1].UA, "NUL 剔除应在列长截断之前")
}
