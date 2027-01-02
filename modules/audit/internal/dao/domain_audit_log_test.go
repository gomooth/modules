package dao_test

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	_ "time/tzdata" // 内嵌 tz 数据库：无系统 tzdata 的 runner 上 LoadLocation 亦可用

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"server-api/internal/config"
	"server-api/internal/database"
	"server-api/internal/global"
	"server-api/modules/audit/internal/dao"
	"server-api/modules/audit/internal/filter"
	"server-api/modules/audit/internal/model"
	sharedaudit "server-api/shared/audit"
)

// 本用例族的数据隔离：对象类型取用例族标记值（共享表的其他用例族不会撞），用后
// 即清（含失败运行残留）；操作者取 9101xx 段。
const (
	daoTestObjectType      = "t-dao-domain"
	daoTestActor1     uint = 910101
	daoTestActor2     uint = 910102
)

func openDomainLogs(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.DomainAuditLog{}))
	cleanup := func() { db.Exec("DELETE FROM domain_audit_logs WHERE object_type = ?", daoTestObjectType) }
	cleanup()
	t.Cleanup(cleanup)
	return db
}

// seedDomainLogs 固定序落四行（走 DAO 真实写路径，ID 递增序即写入序）：obj-a
// 两行（两个动作、两个操作者）、obj-b 一行；账号覆盖字面 % 与 _（模糊转义的
// 守护样本）。时间戳由 gorm 落库时刻回填。
func seedDomainLogs(t *testing.T) []*model.DomainAuditLog {
	t.Helper()
	rows := []model.DomainAuditLog{
		{ObjectType: daoTestObjectType, ObjectID: "obj-a", ActionType: "create", ActorID: daoTestActor1, Account: "plain@t.com"},
		{ObjectType: daoTestObjectType, ObjectID: "obj-a", ActionType: "update", ActorID: daoTestActor2, Account: "under_score@t.com"},
		{ObjectType: daoTestObjectType, ObjectID: "obj-b", ActionType: "create", ActorID: daoTestActor1, Account: "plain@t.com"},
		{ObjectType: daoTestObjectType, ObjectID: "obj-c", ActionType: "delete", ActorID: daoTestActor2, Account: "50%off@t.com"},
	}
	d := dao.NewDomainAuditLog()
	for i := range rows {
		require.NoError(t, d.Create(context.Background(), &rows[i]))
	}
	return []*model.DomainAuditLog{&rows[0], &rows[1], &rows[2], &rows[3]}
}

// assertIDsDesc 断言行序严格 id 倒序（最新在前——游标与翻页序的守护点）。
func assertIDsDesc(t *testing.T, rows []*model.DomainAuditLog) {
	t.Helper()
	for i := 1; i < len(rows); i++ {
		assert.Greater(t, rows[i-1].ID, rows[i].ID, "应严格 id 倒序（最新在前）")
	}
}

// rowIDs 取行 id 列。
func rowIDs(rows []*model.DomainAuditLog) []uint {
	ids := make([]uint, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	return ids
}

// withFixedLocal 临时把进程 time.Local 钉到 Asia/Shanghai（用例结束还原）：
// sqlite 落盘与时间参数的偏移对齐都取进程本地时区，锚定后时间边界用例与本机
// 时区无关（UTC 宿主的 CI runner 上 UTC 参数分支不退化空跑）。同包用例顺序
// 执行（不开并行），复位保证 -count=2 幂等。
func withFixedLocal(t *testing.T) {
	t.Helper()
	sh, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err, "缺 tzdata（Asia/Shanghai），无法锚定时区形态")
	t.Setenv("TZ", "Asia/Shanghai")
	origLocal := time.Local
	time.Local = sh
	t.Cleanup(func() { time.Local = origLocal })
}

// rawStoredTimeText 读时间列的落盘原始文本（CAST 到字符串不经 time 解析——
// sqlite 保留 ".5"）：CAST 目标按方言分支，MySQL 无 TEXT CAST 目标（用 CHAR），
// CHAR 在 PG 又会截成单字符。文本若带单调钟读数尾缀（m=+…，夹具直传
// time.Now() 才会有）先行截断——其小数点与墙钟亚秒无关。
func rawStoredTimeText(t *testing.T, db *gorm.DB, table, where string, args ...any) string {
	t.Helper()
	castTarget := "TEXT"
	if db.Name() == "mysql" {
		castTarget = "CHAR"
	}
	var raw string
	require.NoError(t, db.Raw(
		"SELECT CAST(created_at AS "+castTarget+") FROM "+table+" WHERE "+where, args...,
	).Scan(&raw).Error)
	require.NotEmpty(t, raw, "门行不存在") // 零行静默空串会被误判为不保真而 skip
	if i := strings.Index(raw, "m="); i > 0 {
		raw = raw[:i]
	}
	return strings.TrimSpace(raw)
}

// storedSubsecondFrac 提取落盘文本的亚秒小数组（去尾零）：无小数点或小数位
// 全零（存储取整丢了亚秒）返回空串。
func storedSubsecondFrac(raw string) string {
	m := regexp.MustCompile(`\.(\d+)`).FindStringSubmatch(raw)
	if m == nil {
		return ""
	}
	return strings.TrimRight(m[1], "0")
}

// sqlRecorder gorm SQL 记录器（Trace 回调收集 Explain 原文）——DAO 查询形态
// 断言用（游标条件/默认排序/过滤参数是否真的进了 SQL）。
type sqlRecorder struct {
	mu   sync.Mutex
	sqls []string
}

func (r *sqlRecorder) LogMode(gormlogger.LogLevel) gormlogger.Interface { return r }
func (r *sqlRecorder) Info(context.Context, string, ...any)             {}
func (r *sqlRecorder) Warn(context.Context, string, ...any)             {}
func (r *sqlRecorder) Error(context.Context, string, ...any)            {}

func (r *sqlRecorder) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	sql, _ := fc()
	r.mu.Lock()
	r.sqls = append(r.sqls, sql)
	r.mu.Unlock()
}

// text 收集到的全部 SQL（按发生序拼接）。
func (r *sqlRecorder) text() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.sqls, "\n")
}

// withSQLCapture 临时把共享连接的 gorm logger 换成记录器（用例结束还原）：
// DAO 的 searcher 构造即持有该连接，每次查询经 WithContext 拷贝当刻 Config
// ——由此截获 DAO 实际发出的 SQL 形态。
func withSQLCapture(t *testing.T, db *gorm.DB) *sqlRecorder {
	t.Helper()
	rec := &sqlRecorder{}
	prev := db.Logger
	db.Logger = rec
	t.Cleanup(func() { db.Logger = prev })
	return rec
}

// TestDomainAuditLogListFilters 对象类型/对象ID/动作/操作人精确过滤 + 账号模糊
// （字面 % 与 _ 经转义按字面匹配，不变成全表通配）+ id DESC 序与分页。
func TestDomainAuditLogListFilters(t *testing.T) {
	openDomainLogs(t)
	rows := seedDomainLogs(t)
	d := dao.NewDomainAuditLog()
	ctx := context.Background()

	// 无过滤（只圈本用例族的对象类型）：全量 id DESC
	got, total, err := d.List(ctx, filter.DomainAuditLog{ObjectType: daoTestObjectType}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(4), total)
	require.Len(t, got, 4)
	assertIDsDesc(t, got)
	allIDs := rowIDs(got)
	wantDesc := rowIDs(rows)
	slices.Reverse(wantDesc) // 写入序反转即全量 id DESC
	assert.Equal(t, wantDesc, allIDs, "id DESC：最新写入在前")

	// 对象类型 + 对象ID
	got, total, err = d.List(ctx, filter.DomainAuditLog{ObjectType: daoTestObjectType, ObjectID: "obj-a"}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	require.Len(t, got, 2)
	assert.Equal(t, []string{"update", "create"}, []string{got[0].ActionType, got[1].ActionType}, "id DESC 序")

	// 动作类型
	got, total, err = d.List(ctx, filter.DomainAuditLog{ObjectType: daoTestObjectType, ActionType: "delete"}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, got, 1)
	assert.Equal(t, "obj-c", got[0].ObjectID)

	// 操作人
	_, total, err = d.List(ctx, filter.DomainAuditLog{ObjectType: daoTestObjectType, ActorID: daoTestActor2}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)

	// 账号模糊：字面 % 与 _ 按字面匹配（未转义即全表通配——这是守护点）
	got, total, err = d.List(ctx, filter.DomainAuditLog{ObjectType: daoTestObjectType, AccountLike: "_"}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), total, "字面下划线只应命中 under_score@t.com")
	require.Len(t, got, 1)
	assert.Equal(t, "under_score@t.com", got[0].Account)

	got, total, err = d.List(ctx, filter.DomainAuditLog{ObjectType: daoTestObjectType, AccountLike: "%"}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), total, "字面百分号只应命中 50%off@t.com")
	require.Len(t, got, 1)
	assert.Equal(t, "50%off@t.com", got[0].Account)

	// 正常模糊仍生效
	_, total, err = d.List(ctx, filter.DomainAuditLog{ObjectType: daoTestObjectType, AccountLike: "t.com"}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(4), total)

	// 分页：offset/limit 拼接还原全量 id DESC
	page1, _, err := d.List(ctx, filter.DomainAuditLog{ObjectType: daoTestObjectType}, 0, 2)
	require.NoError(t, err)
	page2, _, err := d.List(ctx, filter.DomainAuditLog{ObjectType: daoTestObjectType}, 2, 2)
	require.NoError(t, err)
	assertIDsDesc(t, page1)
	assertIDsDesc(t, page2)
	assert.Equal(t, allIDs, append(rowIDs(page1), rowIDs(page2)...), "两页拼接应还原全量且不重叠")
}

// TestDomainAuditLogListTimeRange 时间区间与时区对齐边界：sqlite 把时间按值自身
// 偏移落 TEXT（本用例把进程 time.Local 钉到 Asia/Shanghai），查询参数若按各自
// 偏移序列化（调用方给 UTC 时刻即如此）即退化为跨偏移的字符串比较、日界附近的
// 行漏检——等价瞬间以 UTC 偏移查询是守护点。EndExclusive=true 时 End 为开区间：
// End 正点时刻的行不被命中，缺省闭区间命中。
func TestDomainAuditLogListTimeRange(t *testing.T) {
	db := openDomainLogs(t)
	withFixedLocal(t)

	cst := time.Local                               // 已钉到 Asia/Shanghai：夹具与 TimeArg 的本地偏移同源
	end := time.Date(2026, 12, 14, 0, 0, 0, 0, cst) // 2026-12-14 00:00:00+08:00
	d := dao.NewDomainAuditLog()
	ctx := context.Background()
	inRange := model.DomainAuditLog{ObjectType: daoTestObjectType, ObjectID: "tz-before", ActionType: "create", CreatedAt: end.Add(-500 * time.Millisecond)} // 23:59:59.500
	atEnd := model.DomainAuditLog{ObjectType: daoTestObjectType, ObjectID: "tz-at-end", ActionType: "create", CreatedAt: end}
	require.NoError(t, d.Create(ctx, &inRange))
	require.NoError(t, d.Create(ctx, &atEnd))

	// 门：CAST 原始文本判保真——scan 读回 time.Time 会丢亚秒（sqlite 驱动把
	// 亚秒四舍五入、MySQL datetime(0) 把 .5 挪到次日零点），不能作判据；落盘
	// TEXT 实际保留 ".5"（TestSQLiteTimeColumnTextLayout 已证）。CAST 到字符串
	// 不经 time 解析，读原始文本判小数位。CAST 目标按方言分支：MySQL 无 TEXT
	// CAST 目标（用 CHAR），CHAR 在 PG 会截成单字符。
	raw := rawStoredTimeText(t, db, "domain_audit_logs", "id = ?", inRange.ID)
	if storedSubsecondFrac(raw) == "" {
		t.Skipf("当前方言存储不保留亚秒（写入 %v，落盘原始文本 %q），亚秒行判别只在能保留亚秒的方言上执行",
			inRange.CreatedAt, raw)
	}

	start := time.Date(2026, 12, 13, 0, 0, 0, 0, cst) // 2026-12-13 00:00:00+08:00

	// 东八区墙钟参数 + EndExclusive 开区间：仅 23:59:59.500 命中
	got, total, err := d.List(ctx, filter.DomainAuditLog{
		ObjectType: daoTestObjectType, Start: &start, End: &end, EndExclusive: true,
	}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), total, "23:59:59.500 应命中、End 正点不应被 < 命中")
	require.Len(t, got, 1)
	assert.Equal(t, "tz-before", got[0].ObjectID)

	// 同两时刻以 UTC 偏移查询（等价瞬间、不同偏移文本）：参数与落盘偏移不一致
	// 时仍须同结果——TimeArg 未按本地偏移对齐即在此漏检
	startUTC, endUTC := start.UTC(), end.UTC()
	_, totalUTC, err := d.List(ctx, filter.DomainAuditLog{
		ObjectType: daoTestObjectType, Start: &startUTC, End: &endUTC, EndExclusive: true,
	}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), totalUTC, "跨偏移参数应与本地偏移参数同结果（sqlite TEXT 对齐）")

	// 缺省闭区间：End 正点的行也命中
	_, totalClosed, err := d.List(ctx, filter.DomainAuditLog{
		ObjectType: daoTestObjectType, Start: &start, End: &end,
	}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(2), totalClosed, "闭区间：End 正点的行应命中")
}

// TestDomainAuditLogConsumerPathFourOperators 消费者路径行的时间四算子精确：
// 生产写入链路上 event.At 经 json.Marshal/Unmarshal（time.Time 的 JSON 编码走
// 墙钟字段，单调读数不随序列化），落库行无单调钟尾缀——同刻 >=/<= 命中、
// </> 不命中。行若带尾缀（夹具直传裸 time.Now() 才会有的形态），行文本恒大于
// 同刻参数文本，`>` 必为 1 即红；闭/开边界接错（<=/< 对调）则 dao 两端即红。
func TestDomainAuditLogConsumerPathFourOperators(t *testing.T) {
	db := openDomainLogs(t)
	d := dao.NewDomainAuditLog()
	ctx := context.Background()

	at := time.Date(2026, 12, 14, 10, 0, 0, 0, time.Local)
	payload, err := json.Marshal(sharedaudit.Event{
		ActorID:    daoTestActor1,
		ActionType: "create",
		ObjectType: daoTestObjectType,
		ObjectID:   "obj-mq",
		At:         at,
	})
	require.NoError(t, err)
	var ev sharedaudit.Event
	require.NoError(t, json.Unmarshal(payload, &ev))
	row := model.DomainAuditLog{
		ActorID:    ev.ActorID,
		ActionType: ev.ActionType,
		ObjectType: ev.ObjectType,
		ObjectID:   ev.ObjectID,
		CreatedAt:  ev.At, // JSON 往返后的时刻（消费者落库同源形态）
	}
	require.NoError(t, d.Create(ctx, &row))

	// 四算子对拍（与 TimeArg 用例的 countWhere 同形）：同刻参数、单行约束
	countWhere := func(id uint, op string) int64 {
		t.Helper()
		var n int64
		require.NoError(t, db.Raw("SELECT COUNT(*) FROM domain_audit_logs WHERE id = ? AND created_at "+op, id, database.TimeArg(db, at)).Scan(&n).Error)
		return n
	}
	assert.EqualValues(t, 1, countWhere(row.ID, ">= ?"), "同刻参数（>=）应命中行")
	assert.EqualValues(t, 1, countWhere(row.ID, "<= ?"), "同刻参数（<=）应命中行——闭区间契约，行无尾缀才精确")
	assert.EqualValues(t, 0, countWhere(row.ID, "< ?"), "同刻参数（<）不应命中行")
	assert.EqualValues(t, 0, countWhere(row.ID, "> ?"), "同刻参数（>）不应命中行——行带尾缀则此处必红")

	// dao 两端：同刻闭区间命中、EndExclusive 开边界不命中
	got, total, err := d.List(ctx, filter.DomainAuditLog{ObjectType: daoTestObjectType, Start: &at, End: &at}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), total, "同刻闭区间（Start/End 同值）应命中")
	require.Len(t, got, 1)
	assert.Equal(t, "obj-mq", got[0].ObjectID)

	_, totalOpen, err := d.List(ctx, filter.DomainAuditLog{ObjectType: daoTestObjectType, Start: &at, End: &at, EndExclusive: true}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(0), totalOpen, "EndExclusive 开边界同刻行不应命中")

	// sqlite 结构性证据：落库文本不含单调钟读数尾缀（m=）
	if db.Name() == "sqlite" {
		var stored string
		require.NoError(t, db.Raw(`SELECT CAST(created_at AS TEXT) FROM domain_audit_logs WHERE id = ?`, row.ID).Scan(&stored).Error)
		assert.NotContains(t, stored, "m=", "消费者路径行（At 经 JSON 往返）落库不应带单调钟尾缀")
	}
}

// TestDomainAuditLogCount 过滤条件命中总数（与 List 的 total 同口径）。
func TestDomainAuditLogCount(t *testing.T) {
	openDomainLogs(t)
	seedDomainLogs(t)
	d := dao.NewDomainAuditLog()
	ctx := context.Background()

	total, err := d.Count(ctx, filter.DomainAuditLog{ObjectType: daoTestObjectType})
	require.NoError(t, err)
	assert.Equal(t, int64(4), total)

	total, err = d.Count(ctx, filter.DomainAuditLog{
		ObjectType: daoTestObjectType, ObjectID: "obj-a", ActorID: daoTestActor1,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total, "对象+操作人组合过滤")

	total, err = d.Count(ctx, filter.DomainAuditLog{ObjectType: daoTestObjectType, AccountLike: "_"})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total, "字面下划线只命中一行")
}

// TestDomainAuditLogListBatchFirstBatch 首批（maxID=0）的 SQL 形态与过滤生效：
// 不带 id < 游标条件（空串游标从头部开始——传 "0" 会退化成 id < '0' 空结果）、
// 保持 id DESC 默认排序、时间区间过滤进 SQL；结果只含区间内行且最新在前。
func TestDomainAuditLogListBatchFirstBatch(t *testing.T) {
	db := openDomainLogs(t)
	d := dao.NewDomainAuditLog()
	ctx := context.Background()

	rows := []model.DomainAuditLog{
		{ObjectType: daoTestObjectType, ObjectID: "fb-out", ActionType: "create", CreatedAt: time.Date(2026, 12, 1, 8, 0, 0, 0, time.Local)},
		{ObjectType: daoTestObjectType, ObjectID: "fb-in-1", ActionType: "create", CreatedAt: time.Date(2026, 12, 13, 8, 0, 0, 0, time.Local)},
		{ObjectType: daoTestObjectType, ObjectID: "fb-in-2", ActionType: "update", CreatedAt: time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)},
	}
	for i := range rows {
		require.NoError(t, d.Create(ctx, &rows[i]))
	}

	start := time.Date(2026, 12, 10, 0, 0, 0, 0, time.Local)
	end := time.Date(2026, 12, 20, 0, 0, 0, 0, time.Local)
	f := filter.DomainAuditLog{ObjectType: daoTestObjectType, Start: &start, End: &end, EndExclusive: true}

	rec := withSQLCapture(t, db)
	batch, err := d.ListBatch(ctx, f, 0, 10)
	require.NoError(t, err)

	sql := rec.text()
	assert.NotContains(t, sql, "id <", "首批（maxID=0）不应带 id < 游标条件")
	assert.Contains(t, sql, "ORDER BY id DESC", "游标批量取应保持 id DESC（最新在前）")
	assert.Contains(t, sql, "created_at >=", "时间区间过滤应进 SQL")
	assert.Contains(t, sql, "created_at <", "EndExclusive 开边界应进 SQL")
	assert.NotContains(t, sql, "created_at <=", "EndExclusive=true 不应落闭区间算子")

	// filter 生效：只回区间内两行、严格 id DESC（最新在前）
	require.Len(t, batch, 2)
	assertIDsDesc(t, batch)
	assert.Equal(t, []string{"fb-in-2", "fb-in-1"},
		[]string{batch[0].ObjectID, batch[1].ObjectID}, "区间外的行不应命中")
}

// TestDomainAuditLogListBatchCursor 游标翻页不重不漏：maxID 从 0 起步、按页内
// 末行 ID 推进（maxID > 0 时只取 id < maxID）翻完，收集序严格 id DESC 且并集
// 等于全量（导出免深分页 offset 的前提）。
func TestDomainAuditLogListBatchCursor(t *testing.T) {
	db := openDomainLogs(t)
	rows := seedDomainLogs(t)
	d := dao.NewDomainAuditLog()
	ctx := context.Background()

	f := filter.DomainAuditLog{ObjectType: daoTestObjectType}
	var collected []uint
	maxID := uint(0)
	for {
		batch, err := d.ListBatch(ctx, f, maxID, 2)
		require.NoError(t, err)
		if len(batch) == 0 {
			break
		}
		require.LessOrEqual(t, len(batch), 2, "单页不得超过 limit")
		assertIDsDesc(t, batch)
		collected = append(collected, rowIDs(batch)...)
		maxID = batch[len(batch)-1].ID
	}

	wantDesc := rowIDs(rows)
	slices.Reverse(wantDesc) // 全量 id DESC
	assert.Equal(t, wantDesc, collected, "游标翻页应不重不漏还原全量 id DESC")

	// SQL 形态证据（Explain 原文）：maxID>0 批次带 id < 游标条件，游标值取
	// FormatUint 的字符串形态（searcher 游标契约 CursorPage.Value 为 string）
	rec := withSQLCapture(t, db)
	cursorID := maxID // 游标已停在最旧行：再取一批应为空，SQL 形态仍可断言
	batch, err := d.ListBatch(ctx, f, cursorID, 2)
	require.NoError(t, err)
	assert.Empty(t, batch, "游标已越过最旧行，本批应为空")
	// 引号形态随方言（sqlite 双引号、MySQL/PG 单引号），正则同时钉住两种
	assert.Regexp(t, "id < ['\"]"+strconv.FormatUint(uint64(cursorID), 10)+"['\"]",
		rec.text(), "maxID>0 批次的 SQL 应带 id < 游标条件")
}

// TestDomainAuditLogFacets 空表与非空两态：空表返回空切片（非 nil——词表经检索
// 面直接出 JSON，[] 而非 null）；非空去重升序，空值不进词表、重复值收敛为一条。
// Facets 无过滤参数，为获得确定视图先清空共享表（本进程独占库、同包顺序执行，
// 各用例的行已随 Cleanup 清走）。
func TestDomainAuditLogFacets(t *testing.T) {
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.DomainAuditLog{}))
	cleanup := func() { db.Exec("DELETE FROM domain_audit_logs") }
	cleanup()
	t.Cleanup(cleanup)

	d := dao.NewDomainAuditLog()
	ctx := context.Background()

	// 空表：两侧词表均为空切片而非 nil
	emptyTypes, emptyActions, err := d.Facets(ctx)
	require.NoError(t, err)
	require.NotNil(t, emptyTypes, "空表对象类型词表应为空切片而非 nil")
	require.NotNil(t, emptyActions, "空表动作类型词表应为空切片而非 nil")
	assert.Empty(t, emptyTypes)
	assert.Empty(t, emptyActions)

	for _, row := range []model.DomainAuditLog{
		{ObjectType: "t-order", ActionType: "create"},
		{ObjectType: "t-user", ActionType: "create"},
		{ObjectType: "t-order", ActionType: "update"},
		{ObjectType: "t-item", ActionType: ""}, // 空动作不进词表
		{ObjectType: "", ActionType: "delete"}, // 空对象类型不进词表
	} {
		require.NoError(t, d.Create(ctx, &row))
	}

	objectTypes, actionTypes, err := d.Facets(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"t-item", "t-order", "t-user"}, objectTypes, "对象类型应非空去重升序")
	assert.Equal(t, []string{"create", "delete", "update"}, actionTypes, "动作类型应非空去重升序")
}

// TestDomainAuditLogUnreachableDB 连接不可达：查询面四个方法全部返回错误（查询
// 面不以空结果掩盖连接故障，与 Create 同语义；错误包装见 Create 先例）。
func TestDomainAuditLogUnreachableDB(t *testing.T) {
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

	d := dao.NewDomainAuditLog()
	ctx := context.Background()
	_, _, err := d.List(ctx, filter.DomainAuditLog{}, 0, 10)
	require.Error(t, err, "List 连接不可达应报错")
	_, err = d.Count(ctx, filter.DomainAuditLog{})
	require.Error(t, err, "Count 连接不可达应报错")
	_, err = d.ListBatch(ctx, filter.DomainAuditLog{}, 0, 10)
	require.Error(t, err, "ListBatch 连接不可达应报错")
	_, _, err = d.Facets(ctx)
	require.Error(t, err, "Facets 连接不可达应报错")
}
