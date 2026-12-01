package openapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/shared/health"
	"server-api/testhelper"
)

// TestMain 重档初始化：Readiness 聚合检查真实基础设施（DB ping / Redis ping /
// 系统资源，未启用组件 skip 不算 fail）——轻档不连 DB，就绪探针无法全绿。
func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// TestOpenAPIHealthProbes 开放面健康探针（K8s/负载均衡就绪探测，spec item 7）：
// 面壳内联 health 子集挂 /healthz /readyz（复用 shared/health Controller，
// 不带 /storage 静态）。真实 HTTP 断言：存活恒 200；就绪聚合通过非 503。
// （面级限流/缓存件已归 openapiport 端口装配——B 波 spec D4，本测试
// 不再覆盖该链；探针行为不变。）
func TestOpenAPIHealthProbes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	// 面路由的前提：端口基础链的协议级中间件（RESTful 响应依赖 HttpContext 注入的上下文）
	router.Use(middleware.HttpContext())
	Register(router)
	srv := httptest.NewServer(router)
	defer srv.Close()

	// 存活探针：进程存活即 200
	respLive, err := http.Get(srv.URL + "/healthz")
	require.NoError(t, err)
	defer respLive.Body.Close()
	assert.Equal(t, http.StatusOK, respLive.StatusCode, "GET /healthz 应 200（存活探针）")
	var live health.LivenessResponse
	require.NoError(t, json.NewDecoder(respLive.Body).Decode(&live))
	assert.Equal(t, health.OK, live.Status, "存活状态应为 ok")

	// 就绪探针：DB/Redis/系统聚合通过（未启用组件 skip 不算 fail），失败才 503
	respReady, err := http.Get(srv.URL + "/readyz")
	require.NoError(t, err)
	defer respReady.Body.Close()
	assert.Equal(t, http.StatusOK, respReady.StatusCode, "GET /readyz 应 200（就绪聚合通过，非 503）")
	var ready health.ReadinessResponse
	require.NoError(t, json.NewDecoder(respReady.Body).Decode(&ready))
	assert.Equal(t, health.OK, ready.Status, "就绪聚合状态应为 ok")
}
