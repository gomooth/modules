package domainaudit_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/httpcontext"
	"github.com/gomooth/pkg/http/jwt"
	pkgmw "github.com/gomooth/pkg/http/middleware"
	"github.com/gomooth/pkg/http/restful"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/audit"
	"server-api/modules/audit/internal/dao"
	"server-api/modules/audit/internal/model"
	domainauditsvc "server-api/modules/audit/internal/service/admin/domainaudit"
	"server-api/shared/facepath"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// 本用例族的数据隔离：对象类型取本用例族标记，用后即清（含失败运行残留）。
const ctrlTestObjectType = "t-ctrl-domain"

// testRole 测试用角色（IRole 最小实现——跨模块不 import account 内部 attr）。
type testRole string

func (r testRole) String() string { return string(r) }

// adminToken 签发 admin 面超管 access token（face claim 随签发写入——与生产
// issueToken 同形，faceGuard 校验段放行本面）。stateless 缺省链的封禁段只读
// Redis 键、客户端未装配即放行，不需用户行。
func adminToken(t *testing.T) string {
	t.Helper()
	tk, err := jwt.NewTokenBuilder([]byte(global.Config().App.Secret), httpcontext.User{
		ID:      920301,
		Account: "domain-audit-export@t.com",
		Name:    "导出管理员",
		Roles:   []httpcontext.IRole{testRole("super")},
	}).
		WithIssuer(global.Config().App.ID).
		WithExtendData("face", "admin"). // 面标识：faceGuard 面绑定校验
		WithExpiration(time.Hour).
		Build()
	require.NoError(t, err)
	tokenStr, err := tk.ToString(t.Context())
	require.NoError(t, err)
	return tokenStr
}

// setupDomainAuditCtrlTest 门控开启 + 种子数据 + 完整 guard 链挂载（门控闭包
// → 面壳 → AdminGuard 真实链：RESTFulWithIgnores + JWT + 面绑定 + 角色段），
// httptest.NewServer 起真实监听——响应头可达性断言走真实请求（测试约定）。
func setupDomainAuditCtrlTest(t *testing.T) *httptest.Server {
	return setupDomainAuditCtrlTestWithIsolation(t, "")
}

// setupDomainAuditCtrlTestWithIsolation 同上，另可指定管理端口的目录隔离模式
// （"" = 缺省 path）。隔离模式在挂载期前切换（facepath 前缀与豁免登记同在
// 挂载期求值——先切模式再 AdminAPIRegister 才能同源），用例结束复位，写法同
// facepath/guard 的隔离切换先例（内存态 + t.Cleanup，count=2 幂等）。
func setupDomainAuditCtrlTestWithIsolation(t *testing.T, isolation string) *httptest.Server {
	t.Helper()
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.DomainAuditLog{}))
	cleanup := func() { db.Exec("DELETE FROM domain_audit_logs WHERE object_type = ?", ctrlTestObjectType) }
	cleanup()
	t.Cleanup(cleanup)

	// 启动态门控开（routes_test 同款：改内存态 + t.Cleanup 复位，count=2 幂等）
	cfg := config.Current()
	oldEnabled := cfg.Server.Admin.Audit.Enabled
	cfg.Server.Admin.Audit.Enabled = true
	t.Cleanup(func() { cfg.Server.Admin.Audit.Enabled = oldEnabled })

	// 隔离模式切换（须在挂载前）：domain 下 facepath 前缀无端口段（/audit/...）
	if isolation != "" {
		oldIsolation := cfg.Server.Admin.Isolation
		cfg.Server.Admin.Isolation = isolation
		t.Cleanup(func() { cfg.Server.Admin.Isolation = oldIsolation })
	}

	// 种子 3 行（超限用例以 ExportMaxRows=2 触发 12002）
	d := dao.NewDomainAuditLog()
	for i := 0; i < 3; i++ {
		row := model.DomainAuditLog{
			ObjectType: ctrlTestObjectType,
			ObjectID:   "obj-" + string(rune('a'+i)),
			ActionType: "create",
			ActorID:    920301,
			Account:    "ctrl-export@t.com",
			After:      `{"v":` + string(rune('1'+i)) + `}`,
		}
		require.NoError(t, d.Create(context.Background(), &row))
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	// 端口基础链前置（RESTFul 解析依赖 HttpContext 注入的上下文），门控闭包
	// 挂真实面壳——guard 链与豁免登记同生产形态
	r.Use(pkgmw.HttpContext())
	audit.AdminAPIRegister(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	// 整清即 scoped：ResetForTest 清全部登记面，本包无用例依赖跨用例留存
	// 登记——每次 setup 经 AdminAPIRegister 重登记豁免三元组；audit_test 包
	// migrate_test.go 已是同款整清先例
	t.Cleanup(registry.ResetForTest)
	return srv
}

// TestControllerExportContentNegotiation 导出端点内容协商豁免（真实 HTTP）：
// Accept: text/csv 与 */* 均放行并带下载头；同 Accept 的非豁免端点仍 400
// （豁免不是「链上无件」）；非法 format 400；超限 400 + 12002。
func TestControllerExportContentNegotiation(t *testing.T) {
	srv := setupDomainAuditCtrlTest(t)
	token := adminToken(t)
	prefix := facepath.Prefix("admin", "audit")

	get := func(path, accept string) (*http.Response, string) {
		req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		require.NoError(t, err)
		req.Header.Set(jwt.AuthorizationHeaderKey, jwt.AuthorizationValue(token))
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		return resp, string(body)
	}

	// 豁免生效：text/csv 与 */* 均放行（内容协商不再 400 拦截流式下载）
	for _, accept := range []string{"text/csv", "*/*"} {
		resp, body := get(prefix+"/domain-audits/export?format=csv&object_type="+ctrlTestObjectType, accept)
		require.Equal(t, http.StatusOK, resp.StatusCode, "Accept=%s 应被豁免放行", accept)
		assert.Equal(t, "text/csv; charset=utf-8", resp.Header.Get("Content-Type"))
		assert.Contains(t, resp.Header.Get("Content-Disposition"), `attachment; filename="domain-audits-`)
		assert.True(t, bytes.HasPrefix([]byte(body), []byte{0xEF, 0xBB, 0xBF}), "CSV 应以 UTF-8 BOM 开头")
	}

	// 对照：同 Accept 的非豁免端点仍被内容协商拦截（豁免登记精准命中导出端点）；
	// 该拦截在框架 RESTFul 中间件内裸 400（无 Error-Code 头/无错误体），只断状态
	resp, _ := get(prefix+"/domain-audits", "text/csv")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "非豁免端点 Accept: text/csv 应仍 400")

	// 非法 format → 400 + 10001
	resp, _ = get(prefix+"/domain-audits/export?format=xml", "text/csv")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "非法 format 应 400")
	assert.Equal(t, "10001", resp.Header.Get(restful.ErrorCodeHeaderKey))

	// 超限 → 400 + 12002（上限调小复现，t.Cleanup 还原——count=2 幂等）
	oldMax := domainauditsvc.ExportMaxRows
	domainauditsvc.ExportMaxRows = 2
	t.Cleanup(func() { domainauditsvc.ExportMaxRows = oldMax })
	resp, body := get(prefix+"/domain-audits/export?object_type="+ctrlTestObjectType, "text/csv")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "超限应 400")
	assert.Equal(t, "12002", resp.Header.Get(restful.ErrorCodeHeaderKey), "超限应带 12002 错误码")
	assert.Contains(t, body, "12002", "错误码应进响应体（主通道）")
}

// TestControllerExportContentNegotiationDomainIsolation 域名隔离形态的导出豁免
// （真实 HTTP，完整 AdminGuard）：[server.admin].isolation=domain 时 facepath
// 前缀无端口段（/audit/...），豁免登记与路由同在挂载期经 facepath 求值——
// Accept: text/csv 在 /audit 前缀下同样命中豁免返回 200 下载头（豁免路径若
// 失配即被内容协商拦 400，本用例钉住「隔离模式切换不失配」的真实链路行为）。
func TestControllerExportContentNegotiationDomainIsolation(t *testing.T) {
	srv := setupDomainAuditCtrlTestWithIsolation(t, "domain")
	token := adminToken(t)
	prefix := facepath.Prefix("admin", "audit")
	require.Equal(t, "/audit", prefix, "域名隔离下前缀应无端口段")

	get := func(path, accept string) (*http.Response, string) {
		req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		require.NoError(t, err)
		req.Header.Set(jwt.AuthorizationHeaderKey, jwt.AuthorizationValue(token))
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		return resp, string(body)
	}

	// 豁免生效：域名隔离前缀下 text/csv 放行并带下载头
	resp, body := get(prefix+"/domain-audits/export?format=csv&object_type="+ctrlTestObjectType, "text/csv")
	require.Equal(t, http.StatusOK, resp.StatusCode, "域名隔离下豁免应命中")
	assert.Equal(t, "text/csv; charset=utf-8", resp.Header.Get("Content-Type"))
	assert.Contains(t, resp.Header.Get("Content-Disposition"), `attachment; filename="domain-audits-`)
	assert.True(t, bytes.HasPrefix([]byte(body), []byte{0xEF, 0xBB, 0xBF}), "CSV 应以 UTF-8 BOM 开头")

	// 对照：同 Accept 的非豁免端点仍 400（豁免精准命中导出端点，非「链上无件」）
	resp, _ = get(prefix+"/domain-audits", "text/csv")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "域名隔离下非豁免端点仍应被内容协商拦截")
}

// TestControllerListAndFacets 检索与筛选项端点（完整 guard 链 + 真实 HTTP 冒烟）：
// 分页响应结构与词表空切片非 null。
func TestControllerListAndFacets(t *testing.T) {
	srv := setupDomainAuditCtrlTest(t)
	token := adminToken(t)
	prefix := facepath.Prefix("admin", "audit")

	get := func(path string) (*http.Response, string) {
		req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		require.NoError(t, err)
		req.Header.Set(jwt.AuthorizationHeaderKey, jwt.AuthorizationValue(token))
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		return resp, string(body)
	}

	resp, body := get(prefix + "/domain-audits?object_type=" + ctrlTestObjectType + "&page=1&page_size=2")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, body, `"total":3`)
	assert.Contains(t, body, `"objectType":"`+ctrlTestObjectType+`"`)

	resp, body = get(prefix + "/domain-audits/facets")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, body, `"objectTypes":[`)
	assert.Contains(t, body, ctrlTestObjectType)
	assert.NotContains(t, body, `"objectTypes":null`)
	assert.NotContains(t, body, `"actionTypes":null`)
}
