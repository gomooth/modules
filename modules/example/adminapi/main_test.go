package adminapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/registry"
	"server-api/testhelper"
)

// TestMain 重档初始化：管理端 guard 链（JWT+角色+审计身份）触碰会话与用户数据——
// 无 token 拒绝路径需要真实装配（拒绝是 401 而非装配期 panic）。
func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// TestStreamDemoGuarded 真实 guard 链下：带事件流 Accept、无 token 的请求得 401 而非 400——
// RESTFul 段在链最前，豁免已登记才会走到鉴权；401 同时证明域路由收在 protected 组内。
func TestStreamDemoGuarded(t *testing.T) {
	t.Cleanup(registry.ResetForTest)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	// 面路由的前提：端口基础链的协议级中间件（RESTful 响应依赖 HttpContext 注入的上下文）
	router.Use(middleware.HttpContext())
	Register(router)
	srv := httptest.NewServer(router)
	defer srv.Close()

	req, err := http.NewRequest(http.MethodGet, srv.URL+"/admin/example/stream/demo", nil)
	require.NoError(t, err)
	req.Header.Set("Accept", "text/event-stream")
	resp, err := srv.Client().Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "无 token 应被管理端鉴权链拒绝（401）；若为 400 则豁免未生效")
}
