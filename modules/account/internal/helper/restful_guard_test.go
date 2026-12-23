package helper

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"

	"server-api/internal/config"
	"server-api/internal/registry"
	"server-api/shared/facepath"
)

// setAdminIsolation 直改管理端口隔离模式（纯单测内存态），用例结束复位。
func setAdminIsolation(t *testing.T, isolation string) {
	t.Helper()
	c := config.Current()
	saved := c.Server.Admin.Isolation
	c.Server.Admin.Isolation = isolation
	t.Cleanup(func() { c.Server.Admin.Isolation = saved })
}

// streamRequest 构造带 SSE Accept 的请求（内容协商必然拒绝的形态）。
func streamRequest(method, path string) *http.Request {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Accept", "text/event-stream")
	return req
}

// TestRestfulGuardHonorsRegisteredIgnore 登记豁免的流式端点放行抵达终端；
// 未登记路径同形态请求照常被内容协商拦截（400、不达终端）。
func TestRestfulGuardHonorsRegisteredIgnore(t *testing.T) {
	// 登记表注册即挂清理：消除复跑迭代间的跑序耦合
	t.Cleanup(registry.ResetForTest)
	gin.SetMode(gin.TestMode)

	path := facepath.Prefix("admin", "x") + "/stream"
	registry.RegisterRESTFulIgnore(registry.PortAdmin, http.MethodGet, path)

	hit := false
	terminal := func(c *gin.Context) { hit = true; c.Status(http.StatusOK) }
	r := gin.New()
	r.GET(path, RestfulGuard(registry.PortAdmin), terminal)
	plain := facepath.Prefix("admin", "account") + "/plain"
	r.GET(plain, RestfulGuard(registry.PortAdmin), terminal)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, streamRequest(http.MethodGet, path))
	assert.Equal(t, http.StatusOK, w.Code, "登记豁免的流式端点应放行")
	assert.True(t, hit, "登记豁免的端点应抵达终端")

	hit = false
	w = httptest.NewRecorder()
	r.ServeHTTP(w, streamRequest(http.MethodGet, plain))
	assert.Equal(t, http.StatusBadRequest, w.Code, "未登记路径照常内容协商拦截")
	assert.False(t, hit, "被拦截请求不应抵达终端")
}

// TestRestfulGuardMethodCaseInsensitive 方法大小写不敏感：登记与请求两侧大小写
// 不一致（登记小写 get、请求大写 GET）仍按 EqualFold 命中放行——gin 路由注册
// 强制方法大写（^[A-Z]+$），小写请求方法过不了路由建树，故小写侧落在登记表。
// 未登记的 POST 同路径仍被内容协商拦截。
func TestRestfulGuardMethodCaseInsensitive(t *testing.T) {
	// 登记表注册即挂清理：消除复跑迭代间的跑序耦合
	t.Cleanup(registry.ResetForTest)
	gin.SetMode(gin.TestMode)

	path := facepath.Prefix("admin", "x") + "/stream"
	registry.RegisterRESTFulIgnore(registry.PortAdmin, "get", path) // 小写登记

	hit := false
	terminal := func(c *gin.Context) { hit = true; c.Status(http.StatusOK) }
	r := gin.New()
	r.GET(path, RestfulGuard(registry.PortAdmin), terminal)
	r.POST(path, RestfulGuard(registry.PortAdmin), terminal)

	// 大写 GET 请求：与登记的小写 get EqualFold 命中 → 放行
	w := httptest.NewRecorder()
	r.ServeHTTP(w, streamRequest(http.MethodGet, path))
	assert.Equal(t, http.StatusOK, w.Code, "登记与请求方法大小写不一致应放行")
	assert.True(t, hit, "方法大小写不敏感放行应抵达终端")

	// 同路径 POST（登记的是 get）：方法不命中 → 拦截
	hit = false
	w = httptest.NewRecorder()
	r.ServeHTTP(w, streamRequest(http.MethodPost, path))
	assert.Equal(t, http.StatusBadRequest, w.Code, "未登记方法不得放行")
	assert.False(t, hit, "被拦截请求不应抵达终端")
}

// TestRestfulGuardFollowsIsolation 豁免路径经 facepath 挂载期求值：path 隔离
// 带端口段、domain 隔离只有模块段——硬编码会在域名隔离部署下失配（豁免永不
// 命中，端点被内容协商拦截出 400）。
func TestRestfulGuardFollowsIsolation(t *testing.T) {
	// 登记表注册即挂清理：消除复跑迭代间的跑序耦合
	t.Cleanup(registry.ResetForTest)
	gin.SetMode(gin.TestMode)

	for _, mode := range []string{"path", "domain"} {
		setAdminIsolation(t, mode)
		path := facepath.Prefix("admin", "x") + "/stream"
		registry.RegisterRESTFulIgnore(registry.PortAdmin, http.MethodGet, path)

		hit := false
		terminal := func(c *gin.Context) { hit = true; c.Status(http.StatusOK) }
		r := gin.New()
		r.GET(path, RestfulGuard(registry.PortAdmin), terminal)

		w := httptest.NewRecorder()
		r.ServeHTTP(w, streamRequest(http.MethodGet, path))
		assert.Equal(t, http.StatusOK, w.Code, mode+" 隔离下登记路径应放行")
		assert.True(t, hit, mode+" 隔离下终端应执行")
	}
}
