package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/shared/health"
	"server-api/testhelper"
)

// TestMain 重档初始化：Readiness 聚合检查真实基础设施（DB ping / Redis ping /
// 系统资源，未启用组件 skip 不算 fail）——就绪探针要全绿必须连 DB。
func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// TestRegisterProbes 探针子集挂载（RegisterProbes 供端口装配层注册，
// 与 Register 的差异：不带 /storage 静态资源）。
// 真实 HTTP 断言：四条探针全 200（存活恒 200、就绪聚合通过）；
// 路由表断言：探针子集不挂 /storage 静态路由。
func TestRegisterProbes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	RegisterProbes(router)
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

	// 兼容 ping 与数据接收端点
	respPing, err := http.Get(srv.URL + "/ping")
	require.NoError(t, err)
	defer respPing.Body.Close()
	assert.Equal(t, http.StatusOK, respPing.StatusCode, "GET /ping 应 200")

	respEP, err := http.Get(srv.URL + "/endpoint")
	require.NoError(t, err)
	defer respEP.Body.Close()
	assert.Equal(t, http.StatusOK, respEP.StatusCode, "GET /endpoint 应 200")

	// 探针子集不挂静态资源路由（Register 才带 /storage）
	for _, r := range router.Routes() {
		assert.NotEqual(t, "/storage/*filepath", r.Path, "RegisterProbes 不应挂 /storage 静态路由")
	}
}
