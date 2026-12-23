package audit_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/restful"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	auditdom "server-api/modules/audit/adminapi/audit"
	"server-api/modules/audit/internal/dao"
	"server-api/modules/audit/internal/model"
	svc "server-api/modules/audit/internal/service/admin/audit"
	"server-api/shared/facepath"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// 数据隔离：service 侧同族（路由前缀 /audit-api-t*，用后即清）。
func setupAuditAPITest(t *testing.T) {
	t.Helper()
	db, err := global.Database().Get(dao.DBName())
	if err != nil {
		t.Fatal(err)
	}
	if err := dao.SetupAuditTablesForTest(); err != nil {
		t.Fatal(err)
	}
	cleanup := func() { db.Exec("DELETE FROM audit_logs WHERE route LIKE '/audit-api-t%'") }
	cleanup()
	t.Cleanup(cleanup)

	ctx := context.Background()
	if err := dao.NewAuditLog().Save(ctx, []model.AuditLog{
		{Port: "admin", UserID: 920001, Account: "q1@t.com", Role: "super",
			Method: "POST", Route: "/audit-api-t-a", Status: 201, LatencyMs: 5,
			IP: "127.0.0.1", UA: "ua", TraceID: "tid-1", BodyDigest: `{"k":"v"}`},
		{Port: "admin", UserID: 920002, Account: "q2@t.com", Role: "super",
			Method: "GET", Route: "/audit-api-t-b", Status: 200, LatencyMs: 2,
			IP: "127.0.0.1", UA: "ua", TraceID: "tid-2", BodyDigest: "page=1"},
		{Port: "admin", UserID: 920002, Account: "q2@t.com", Role: "super",
			Method: "GET", Route: "/audit-api-t-c", Status: 404, LatencyMs: 9,
			IP: "127.0.0.1", UA: "ua", TraceID: "tid-3", BodyDigest: ""},
	}); err != nil {
		t.Fatal(err)
	}
}

// TestControllerListParamErrors controller 层（真实 HTTP）：page 非法形态 →
// 携带 10001 错误码的错误响应（X-Error-Code 头），不再是无码裸 500
// （page=abc 绑定错）或静默 200 收敛（越界形态）。响应头可达性断言
// 须走 httptest.NewServer 真实请求（测试约定）。
func TestControllerListParamErrors(t *testing.T) {
	setupAuditAPITest(t)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group(facepath.Prefix("admin", "audit"))
	auditdom.Register(g)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	// 合法形态先行回归（真实链路 200，防桩误配）；缺 page（form 绑定零值 0）
	// 缺省按第 1 页
	resp, err := http.Get(srv.URL + facepath.Prefix("admin", "audit") + "/audits?page=1&page_size=1")
	if err != nil {
		t.Fatal(err)
	}
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusOK, resp.StatusCode)

	resp, err = http.Get(srv.URL + facepath.Prefix("admin", "audit") + "/audits")
	if err != nil {
		t.Fatal(err)
	}
	bodyDefault, err := io.ReadAll(resp.Body)
	require.NoError(t, resp.Body.Close())
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, "缺 page 应缺省按第 1 页，而非 10001")
	assert.NotContains(t, string(bodyDefault), "Internal Server Error")

	for _, q := range []string{
		"page=abc",        // 绑定错（非数字）→ 10001 而非裸 500
		"page=-1",         // 越界 → 10001（page=0 已改为缺省第 1 页）
		"page=10001",      // 界限+1 → 10001
		"page=2147483648", // 溢出字面量 → 10001（绑定或界限任一路径）
	} {
		t.Run(q, func(t *testing.T) {
			resp, err := http.Get(srv.URL + facepath.Prefix("admin", "audit") + "/audits?" + q)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()

			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}

			assert.NotEqual(t, http.StatusOK, resp.StatusCode, "非法 page 应报错")
			assert.Equal(t, "10001", resp.Header.Get(restful.ErrorCodeHeaderKey),
				"应携带 10001 错误码头")
			assert.NotContains(t, string(body), "Internal Server Error",
				"不应是无错误码的裸 500 响应")
		})
	}
}

func TestControllerList(t *testing.T) {
	setupAuditAPITest(t)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group(facepath.Prefix("admin", "audit")) // 代挂形态：受保护组前缀（guard 由真实代挂处注入，此处直测查询面）
	auditdom.Register(g)

	req := httptest.NewRequest(http.MethodGet, facepath.Prefix("admin", "audit")+"/audits?user_id=920002&page=1&page_size=1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)

	var body svc.ListResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, int64(2), body.Total)
	require.Len(t, body.Items, 1)
	assert.Equal(t, "/audit-api-t-c", body.Items[0].Route)
	assert.NotZero(t, body.Items[0].ID)
	assert.False(t, body.Items[0].CreatedAt.IsZero())

	// 非法 start → 错误响应（restful 统一出口，非 200）
	req2 := httptest.NewRequest(http.MethodGet, facepath.Prefix("admin", "audit")+"/audits?start=bad", nil)
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req2)
	assert.NotEqual(t, http.StatusOK, w2.Code, "非法时间参数应报错")

	// 空结果：items 空数组而非 null
	req3 := httptest.NewRequest(http.MethodGet, facepath.Prefix("admin", "audit")+"/audits?user_id=999999&page=1", nil)
	w3 := httptest.NewRecorder()
	r.ServeHTTP(w3, req3)
	require.Equal(t, http.StatusOK, w3.Code)
	assert.Contains(t, w3.Body.String(), `"items":[]`)
}
