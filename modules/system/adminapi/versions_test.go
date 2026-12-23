package adminapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	svc "server-api/modules/system/internal/service/admin/versions"
	"server-api/testhelper"
)

// TestMain 重档初始化：管理端 guard 链（JWT+角色+审计身份）触碰会话与
// 用户数据——无 token 拒绝路径需要真实装配（拒绝是 401 而非装配期 panic）。
func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// TestVersionsGuarded 受保护路由无 token 拒绝：管理端鉴权链拦截为 401
// 而非 500——证明域路由确实收在 protected 组内。
func TestVersionsGuarded(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	// 面路由的前提：端口基础链的协议级中间件（RESTful 响应依赖 HttpContext 注入的上下文）
	router.Use(middleware.HttpContext())
	Register(router)
	srv := httptest.NewServer(router)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/admin/system/versions/current")
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "无 token 请求应被管理端鉴权链拒绝（401）")
}

// TestVersionsService 版本信息回显：BuildParam 注入值逐字段回显；
// 零值态 version=unknown（ldflags 未注入时的诚实回显，不隐藏不猜测）。
func TestVersionsService(t *testing.T) {
	orig := global.BuildParam
	t.Cleanup(func() { global.BuildParam = orig })

	global.BuildParam = global.AppBuildParam{
		Version:   "v1.2.3",
		BuildTime: "2026-12-02 11:00:00",
		GitCommit: "abc1234",
	}
	res, err := new(svc.Service).Current(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "v1.2.3", res.Version)
	assert.Equal(t, "2026-12-02 11:00:00", res.BuildTime)
	assert.Equal(t, "abc1234", res.GitCommit)
	assert.NotEmpty(t, res.Env, "运行环境标识应非空（测试装配环境）")

	// 零值态：service 不加戏——BuildParam 给什么回什么（运行期 "unknown" 来自
	// cmd/server 包级 ldflags 变量缺省，非 BuildParam 零值；此处零值即空串）
	global.BuildParam = global.AppBuildParam{}
	res, err = new(svc.Service).Current(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "", res.Version, "零值 BuildParam 应原样回显空串")
}
