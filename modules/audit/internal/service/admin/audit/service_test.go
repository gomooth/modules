package audit_test

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gomooth/xerror"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/audit/internal/dao"
	"server-api/modules/audit/internal/model"
	auditsvc "server-api/modules/audit/internal/service/admin/audit"
	"server-api/shared/ecode"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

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

// 数据隔离：本用例族的路由前缀 /audit-api-t*，用后即清（含失败运行残留）。
func setupAuditAPITest(t *testing.T) {
	t.Helper()
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	require.NoError(t, dao.SetupAuditTablesForTest())
	cleanup := func() { db.Exec("DELETE FROM audit_logs WHERE route LIKE '/audit-api-t%'") }
	cleanup()
	t.Cleanup(cleanup)

	ctx := context.Background()
	require.NoError(t, dao.NewAuditLog().Save(ctx, []model.AuditLog{
		{Port: "admin", UserID: 920001, Account: "q1@t.com", Role: "super",
			Method: "POST", Route: "/audit-api-t-a", Status: 201, LatencyMs: 5,
			IP: "127.0.0.1", UA: "ua", TraceID: "tid-1", BodyDigest: `{"k":"v"}`},
		{Port: "admin", UserID: 920002, Account: "q2@t.com", Role: "super",
			Method: "GET", Route: "/audit-api-t-b", Status: 200, LatencyMs: 2,
			IP: "127.0.0.1", UA: "ua", TraceID: "tid-2", BodyDigest: "page=1"},
		{Port: "admin", UserID: 920002, Account: "q2@t.com", Role: "super",
			Method: "GET", Route: "/audit-api-t-c", Status: 404, LatencyMs: 9,
			IP: "127.0.0.1", UA: "ua", TraceID: "tid-3", BodyDigest: ""},
	}))
}

// TestServiceList service 层：默认分页、user_id 过滤、时间范围（date-only end 含当日）。
func TestServiceList(t *testing.T) {
	setupAuditAPITest(t)

	res, err := new(auditsvc.Service).List(context.Background(), &auditsvc.ListRequest{UserID: 920002, Page: 1})
	require.NoError(t, err)
	assert.Equal(t, int64(2), res.Total)
	require.Len(t, res.Items, 2)
	// 最新在前（ID 倒序）
	assert.Equal(t, "/audit-api-t-c", res.Items[0].Route)
	assert.Equal(t, 404, res.Items[0].Status)
	assert.Equal(t, int64(9), res.Items[0].LatencyMs)
	assert.Equal(t, "admin", res.Items[0].Port)
	assert.Equal(t, "q2@t.com", res.Items[0].Account)
	assert.Equal(t, "tid-3", res.Items[0].TraceID)

	// 分页：page=2, page_size=1 → 第 2 行
	res, err = new(auditsvc.Service).List(context.Background(), &auditsvc.ListRequest{UserID: 920002, Page: 2, PageSize: 1})
	require.NoError(t, err)
	assert.Equal(t, int64(2), res.Total)
	require.Len(t, res.Items, 1)
	assert.Equal(t, "/audit-api-t-b", res.Items[0].Route)
	assert.Equal(t, "page=1", res.Items[0].BodyDigest)

	// route 精确过滤
	res, err = new(auditsvc.Service).List(context.Background(), &auditsvc.ListRequest{Route: "/audit-api-t-a", Page: 1})
	require.NoError(t, err)
	assert.Equal(t, int64(1), res.Total)

	// 时间范围：date-only start 当日零点、date-only end 次日零点开边界（含当日整天）
	today := time.Now().Format("2006-01-02")
	res, err = new(auditsvc.Service).List(context.Background(), &auditsvc.ListRequest{UserID: 920002, Page: 1, Start: today, End: today})
	require.NoError(t, err)
	assert.Equal(t, int64(2), res.Total, "date-only 区间应含当日全部")

	// 非法时间参数 → 10001 语义错误
	_, err = new(auditsvc.Service).List(context.Background(), &auditsvc.ListRequest{Page: 1, Start: "not-a-time"})
	assert.Error(t, err)
	_, err = new(auditsvc.Service).List(context.Background(), &auditsvc.ListRequest{Page: 1, End: "31-02-2026 25:00"})
	assert.Error(t, err)
}

// TestListDateOnlyEndIncludesSubsecondRow date-only end 的含当日语义取次日零点
// 开边界：当日 23:59:59.5 的亚秒行命中、次日零点整的行不命中——旧口径
// （23:59:59 闭区间）会漏掉亚秒行，本用例即防回归的判别断言。
// 亚秒判别以 CAST 原始文本为门：scan 读回 time.Time 会丢亚秒（sqlite 驱动
// 四舍五入），不能作判据；落盘 TEXT 实际保留 ".5"。无小数秒精度的存储
// （如 MySQL datetime(0)，落盘文本无小数点）判别无从谈起即跳过留因；
// 能保留亚秒的方言（sqlite/PG）全量执行。
func TestListDateOnlyEndIncludesSubsecondRow(t *testing.T) {
	setupAuditAPITest(t)

	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	ctx := context.Background()
	subsecond := time.Date(2026, 12, 20, 23, 59, 59, 500000000, time.Local)
	nextDay := time.Date(2026, 12, 21, 0, 0, 0, 0, time.Local)
	dayBefore := time.Date(2026, 12, 19, 0, 0, 0, 0, time.Local)
	// 三行共用专用 UserID 900001、查询按它过滤：夹具行（now 时间戳）不再进
	// 计数口径（自隔离，不依赖「运行日在 2026-12-20 之后」的墙钟巧合）
	require.NoError(t, dao.NewAuditLog().Save(ctx, []model.AuditLog{
		{Port: "admin", UserID: 900001, Route: "/audit-api-t-subsec", CreatedAt: subsecond},
		{Port: "admin", UserID: 900001, Route: "/audit-api-t-nextday", CreatedAt: nextDay},
		{Port: "admin", UserID: 900001, Route: "/audit-api-t-daybefore", CreatedAt: dayBefore},
	}))
	t.Cleanup(func() {
		db.Exec("DELETE FROM audit_logs WHERE user_id = 900001")
	})

	// 区间倒序（不依赖亚秒存储）：start=次日零点 与 date-only end=2026-12-20
	// （次日零点开边界）同刻 → 开边界按 start >= end 拦（10001）
	_, err = new(auditsvc.Service).List(ctx, &auditsvc.ListRequest{Page: 1, Start: "2026-12-21", End: "2026-12-20"})
	require.Error(t, err)
	assert.True(t, xerror.IsXCode(err, ecode.ErrorBadRequest),
		"开边界 end 与 start 同刻应报 10001，got %v", err)

	// 门：CAST 原始文本判保真——scan 读回 time.Time 会丢亚秒（sqlite 驱动把
	// 亚秒四舍五入、MySQL datetime(0) 把 .5 挪到次日零点），不能作判据；落盘
	// TEXT 实际保留 ".5"。CAST 到字符串不经 time 解析，读原始文本判小数位。
	raw := rawStoredTimeText(t, db, "audit_logs", "route = ?", "/audit-api-t-subsec")
	if storedSubsecondFrac(raw) == "" {
		t.Skipf("当前方言存储不保留亚秒（写入 %v，落盘原始文本 %q），亚秒行判别只在能保留亚秒的方言上执行",
			subsecond, raw)
	}

	res, err := new(auditsvc.Service).List(ctx, &auditsvc.ListRequest{UserID: 900001, Page: 1, End: "2026-12-20"})
	require.NoError(t, err)
	routes := make([]string, 0, res.Total)
	for _, it := range res.Items {
		routes = append(routes, it.Route)
	}
	assert.Equal(t, int64(2), res.Total, "应命中亚秒行与前一日行，共 2 行")
	assert.Contains(t, routes, "/audit-api-t-subsec", "date-only end 应含当日 23:59:59.5 亚秒行")
	assert.Contains(t, routes, "/audit-api-t-daybefore", "前一日行应命中")
	assert.NotContains(t, routes, "/audit-api-t-nextday", "次日零点整的行不应命中（开边界）")
}

// TestServiceListPageBounds service 层：page 界限校验（深翻页防护）。
// 缺省（form 绑定零值 0）按第 1 页、负值/超上限/溢出字面量 → 10001 语义错误，
// 不再静默收敛越界值；page_size 收敛语义不变（见 auditListMaxPageSize）。界限内
// （1 与上限值）合法。上限内偏移量 10000×100<2^31，乘法溢出随界限自然消除。
func TestServiceListPageBounds(t *testing.T) {
	setupAuditAPITest(t)

	cases := []struct {
		name    string
		page    int
		wantErr bool
	}{
		{name: "page=0 缺省第 1 页", page: 0, wantErr: false},
		{name: "page=-1", page: -1, wantErr: true},
		{name: "page=10001 界限+1", page: 10001, wantErr: true},
		{name: "page=2147483648 溢出字面量", page: 2147483648, wantErr: true},
		{name: "page=1 合法回归", page: 1, wantErr: false},
		{name: "page=10000 界限值合法", page: 10000, wantErr: false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := new(auditsvc.Service).List(context.Background(), &auditsvc.ListRequest{Page: c.page})
			if c.wantErr {
				require.Error(t, err)
				assert.True(t, xerror.IsXCode(err, ecode.ErrorBadRequest),
					"page 越界应为 10001 语义错误，got %v", err)
				assert.Nil(t, res)
				return
			}
			require.NoError(t, err)
			assert.NotNil(t, res)
		})
	}

	// page=0（缺省）应与显式 page=1 同结果（同页同序同 total）
	defaultPage, err := new(auditsvc.Service).List(context.Background(), &auditsvc.ListRequest{Page: 1})
	require.NoError(t, err)
	omitted, err := new(auditsvc.Service).List(context.Background(), &auditsvc.ListRequest{})
	require.NoError(t, err, "缺 page 不应报错，缺省按第 1 页")
	assert.Equal(t, defaultPage.Total, omitted.Total, "缺 page 应与 page=1 同 total")
	if assert.NotEmpty(t, defaultPage.Items) {
		assert.Equal(t, defaultPage.Items[0].ID, omitted.Items[0].ID, "缺 page 应与 page=1 同首页首行")
	}
}

// TestList_PageOutOfRange service 层：page 越界（负值、深翻页超上限）报 10001
// 语义错误——分页换算下沉 pager.ParsePage 后由越界哨兵映射而来，分页库文案
// 不透传。
func TestList_PageOutOfRange(t *testing.T) {
	setupAuditAPITest(t)

	for _, page := range []int{-1, 10001} {
		res, err := new(auditsvc.Service).List(context.Background(), &auditsvc.ListRequest{Page: page})
		require.Error(t, err, "page=%d 应报错", page)
		var xe xerror.XError
		require.True(t, errors.As(err, &xe), "page=%d 应可 errors.As 到 XError，got %T", page, err)
		assert.True(t, xerror.IsXCode(err, ecode.ErrorBadRequest),
			"page=%d 越界应为 10001 语义错误，got %v", page, err)
		assert.Nil(t, res)
	}
}

// TestList_PageZeroIsFirst service 层：page/page_size 均缺省（form 绑定零值 0）
// 按第 1 页、每页 20 条换算——offset=0 首页两行全回且最新在前（id 倒序），
// total 不受缺省影响。
func TestList_PageZeroIsFirst(t *testing.T) {
	setupAuditAPITest(t)

	res, err := new(auditsvc.Service).List(context.Background(), &auditsvc.ListRequest{UserID: 920002})
	require.NoError(t, err)
	assert.Equal(t, int64(2), res.Total)
	require.Len(t, res.Items, 2, "缺省每页 20 条，夹具两行应全回首页（offset=0）")
	assert.Greater(t, res.Items[0].ID, res.Items[1].ID, "最新在前（id 倒序）")
	assert.Equal(t, "/audit-api-t-c", res.Items[0].Route)
}
