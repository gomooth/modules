package account

import (
	"sort"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"

	"server-api/modules/account/adminapi"
	"server-api/modules/account/openapi"
	"server-api/modules/account/userapi"
)

// routeTable 构建面路由表（path → 升序 method 列表），钉住布局迁移的路由不变线。
func routeTable(t *testing.T, register func(*gin.Engine)) map[string][]string {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	register(router)
	out := map[string][]string{}
	for _, r := range router.Routes() {
		out[r.Path] = append(out[r.Path], r.Method)
	}
	for _, ms := range out {
		sort.Strings(ms)
	}
	return out
}

// TestUserAPIRouteTable 用户面路由表（迁移前后不变， 反目标）。
func TestUserAPIRouteTable(t *testing.T) {
	assert.Equal(t, map[string][]string{
		"/user/account/auth/tokens":    {"DELETE", "POST"},
		"/user/account/auth/passwords": {"PUT"},
	}, routeTable(t, userapi.Register))
}

// TestAdminAPIRouteTable 管理面路由表（迁移前后不变， 反目标）。
func TestAdminAPIRouteTable(t *testing.T) {
	assert.Equal(t, map[string][]string{
		"/admin/account/auth/tokens":                      {"DELETE", "POST"},
		"/admin/account/auth/passwords":                   {"PUT"},
		"/admin/account/users":                            {"GET", "POST"},
		"/admin/account/users/:id":                        {"PUT"},
		"/admin/account/files/by-base64/:genre/:business": {"POST"},
		"/admin/account/files/by-chunk/:genre/:business":  {"POST"},
		"/admin/account/files/by-simple/:genre/:business": {"POST"},
	}, routeTable(t, adminapi.Register))
}

// TestOpenAPIRouteTable 开放面路由表（迁移前后不变， 反目标；
// /healthz /readyz 为生产就绪底座新增探针，spec item 7）。
// /endpoint 经 router.Any 挂载，方法集随 gin 版本，只抽查 GET/POST。
func TestOpenAPIRouteTable(t *testing.T) {
	routes := routeTable(t, openapi.Register)
	assert.Contains(t, routes["/endpoint"], "GET")
	assert.Contains(t, routes["/endpoint"], "POST")
	delete(routes, "/endpoint")
	assert.Equal(t, map[string][]string{
		"/healthz":                       {"GET"},
		"/ping":                          {"GET"},
		"/readyz":                        {"GET"},
		"/account/systems/current-times": {"GET"},
		"/account/systems/signatures":    {"POST"},
	}, routes)
}
