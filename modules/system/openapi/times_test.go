package openapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	svc "server-api/modules/system/internal/service/openapi/times"
	"server-api/testhelper"
)

// TestMain 重档初始化：受保护路由的 guard 链触碰 OpenAPP 缓存/DB——
// 无凭证拒绝路径需要真实装配（拒绝是 4xx 而非装配期 panic）。
func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// TestTimesGuarded 受保护路由无凭证拒绝：开放面完整鉴权链（AppID+签名）
// 拦截而非 500——证明域路由确实收在 protected 组内。
func TestTimesGuarded(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	// 面路由的前提：端口基础链的协议级中间件（RESTful 响应依赖 HttpContext 注入的上下文）
	router.Use(middleware.HttpContext())
	Register(router)
	srv := httptest.NewServer(router)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/system/times/current")
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	assert.Less(t, resp.StatusCode, 500, "guard 拒绝应为 4xx，非服务端 500")
	assert.GreaterOrEqual(t, resp.StatusCode, 400, "无凭证请求应被 guard 链拒绝（4xx）")
}

// TestTimesService 服务器时间服务：三字段齐（时区/时间字符串/毫秒时间戳）。
func TestTimesService(t *testing.T) {
	res, err := new(svc.Service).Current(context.Background())
	require.NoError(t, err)
	assert.NotEmpty(t, res.Zone, "时区应非空")
	assert.NotEmpty(t, res.Time, "时间字符串应非空")
	assert.Greater(t, res.Timestamp, int64(0), "毫秒时间戳应为正数")
}
