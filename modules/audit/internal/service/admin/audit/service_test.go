package audit_test

import (
	"context"
	"testing"
	"time"

	"github.com/gomooth/xerror"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/audit/internal/dao"
	"server-api/modules/audit/internal/model"
	auditsvc "server-api/modules/audit/internal/service/admin/audit"
	"server-api/shared/ecode"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// 数据隔离：本用例族的路由前缀 /audit-api-t*，用后即清（含失败运行残留）。
func setupAuditAPITest(t *testing.T) {
	t.Helper()
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.AuditLog{}))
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

	// 时间范围：start 当日 00:00、end 当日 23:59:59（date-only 含当日）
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

// TestServiceListPageBounds service 层：page 界限校验（深翻页防护）。
// 越界（0/负/超上限/溢出字面量）→ 10001 语义错误，不再静默收敛首页；
// page_size 收敛语义不变（见 auditListMaxPageSize）。界限内（1 与上限值）
// 合法。上限内偏移量 10000×100<2^31，乘法溢出随界限自然消除。
func TestServiceListPageBounds(t *testing.T) {
	setupAuditAPITest(t)

	cases := []struct {
		name    string
		page    int
		wantErr bool
	}{
		{name: "page=0", page: 0, wantErr: true},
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
}
