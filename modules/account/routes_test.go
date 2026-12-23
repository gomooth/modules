package account

import (
	"net/http"
	"sort"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"

	"server-api/internal/registry"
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
		"/user/account/auth/tokens":         {"DELETE", "POST"},
		"/user/account/auth/tokens/refresh": {"POST"},
		"/user/account/auth/passwords":      {"PUT"},
	}, routeTable(t, userapi.Register))
}

// TestAdminAPIRouteTable 管理面路由表（迁移前后不变， 反目标）。
func TestAdminAPIRouteTable(t *testing.T) {
	assert.Equal(t, map[string][]string{
		"/admin/account/auth/tokens":                      {"DELETE", "POST"},
		"/admin/account/auth/tokens/refresh":              {"POST"},
		"/admin/account/auth/passwords":                   {"PUT"},
		"/admin/account/users":                            {"GET", "POST"},
		"/admin/account/users/:id":                        {"DELETE", "PUT"},
		"/admin/account/files/by-base64/:genre/:business": {"POST"},
		"/admin/account/files/by-chunk/:genre/:business":  {"POST"},
		"/admin/account/files/by-simple/:genre/:business": {"POST"},
	}, routeTable(t, adminapi.Register))
}

// TestAdminAPIRouteTableOIDCEnabled 门控开启态管理面路由表：OIDC 域 15 条在
// 既有 8 条之上挂载——公开 3（免 JWT，内容协商豁免 + 仅 IP 级限流）+
// 自助 3（受保护组放行）+ 管理 9（AdminGuard）；回调登记内容协商豁免
// （登记在域 router、与路由同生灭——随 oidc.Register 被面壳门控包住）。
func TestAdminAPIRouteTableOIDCEnabled(t *testing.T) {
	withOIDCEnabled(t)
	t.Cleanup(registry.ResetForTest)

	assert.Equal(t, map[string][]string{
		"/admin/account/auth/tokens":                      {"DELETE", "POST"},
		"/admin/account/auth/tokens/refresh":              {"POST"},
		"/admin/account/auth/passwords":                   {"PUT"},
		"/admin/account/users":                            {"GET", "POST"},
		"/admin/account/users/:id":                        {"DELETE", "PUT"},
		"/admin/account/files/by-base64/:genre/:business": {"POST"},
		"/admin/account/files/by-chunk/:genre/:business":  {"POST"},
		"/admin/account/files/by-simple/:genre/:business": {"POST"},
		"/admin/account/oidc/providers/public":            {"GET"},
		"/admin/account/oidc/providers/:id/authorize":     {"POST"},
		"/admin/account/oidc/callback":                    {"POST"},
		"/admin/account/oidc/bindings/me":                 {"GET"},
		"/admin/account/oidc/bindings/me/:id":             {"DELETE"},
		"/admin/account/oidc/bindings/authorize":          {"POST"},
		"/admin/account/oidc/providers":                   {"GET", "POST"},
		"/admin/account/oidc/providers/:id":               {"DELETE", "GET", "PUT"},
		"/admin/account/oidc/providers/:id/test":          {"POST"},
		"/admin/account/oidc/providers/:id/bindings":      {"GET"},
		"/admin/account/oidc/bindings/:id":                {"DELETE"},
		"/admin/account/users/:id/oidc-bindings":          {"GET"},
	}, routeTable(t, adminapi.Register))

	assert.Contains(t, registry.RESTFulIgnores(registry.PortAdmin), registry.RESTFulIgnore{
		Port:   registry.PortAdmin,
		Method: http.MethodPost,
		Path:   "/admin/account/oidc/callback",
	}, "回调应登记内容协商豁免（浏览器重定向链上的协议端点，Accept 不可约束）")
}

// TestAdminAPIRoutesOIDCGateOff 缺省关（门控还原判别）：不翻转门控时管理面
// 路由表无任何 /oidc 路径、豁免表无回调条目。源码序紧随 Enabled 用例之后，
// 「翻转后还原失效」即此红（go test -count=2 两轮 GateOff 均绿才有判别力）。
func TestAdminAPIRoutesOIDCGateOff(t *testing.T) {
	t.Cleanup(registry.ResetForTest)

	for path := range routeTable(t, adminapi.Register) {
		assert.NotContains(t, path, "/oidc", "缺省关：管理面不得挂 /oidc 路由")
	}
	for _, ig := range registry.RESTFulIgnores(registry.PortAdmin) {
		assert.NotContains(t, ig.Path, "/oidc/callback", "缺省关：回调豁免不得登记")
	}
	for _, sr := range registry.SelfServiceRoutes(registry.PortAdmin) {
		assert.NotContains(t, sr.Path, "/oidc/bindings", "缺省关：自助路由不得登记")
	}
}

// TestOpenAPIRouteTable 开放面路由表（探针已上移端口装配层注册，面壳只挂域组合）。
func TestOpenAPIRouteTable(t *testing.T) {
	assert.Equal(t, map[string][]string{
		"/account/signatures": {"POST"},
	}, routeTable(t, openapi.Register))
}
