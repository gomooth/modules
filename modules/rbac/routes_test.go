package rbac

import (
	"sort"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"

	"server-api/modules/rbac/adminapi"
)

// routeTable 构建面路由表（path → 升序 method 列表）。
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

// TestAdminAPIRouteTable rbac 管理面路由表（角色
// CRUD+角色授权合并读写/用户-角色全量替换/用户直授权限+profile+权限点列表/同步/编辑）。
func TestAdminAPIRouteTable(t *testing.T) {
	assert.Equal(t, map[string][]string{
		"/admin/rbac/ping":                            {"GET"},
		"/admin/rbac/profile":                         {"GET"},
		"/admin/rbac/permissions":                     {"GET"},
		"/admin/rbac/permissions/:id":                 {"GET", "PUT"},
		"/admin/rbac/permissions/sync":                {"POST"},
		"/admin/rbac/roles":                           {"GET", "POST"},
		"/admin/rbac/roles/:id":                       {"DELETE", "GET", "PUT"},
		"/admin/rbac/roles/:id/authorization":         {"GET", "PUT"},
		"/admin/rbac/roles/:id/scope":                 {"PUT"},
		"/admin/rbac/roles/users":                     {"GET"},
		"/admin/rbac/roles/users/:userID":             {"GET", "PUT"},
		"/admin/rbac/roles/users/:userID/permissions": {"GET", "PUT"},
		"/admin/rbac/menus":                           {"GET", "POST"},
		"/admin/rbac/menus/:id":                       {"DELETE", "GET", "PUT"},
		"/admin/rbac/departments":                     {"GET", "POST"},
		"/admin/rbac/departments/:id":                 {"DELETE", "GET", "PUT"},
		"/admin/rbac/departments/users/:userID":       {"GET", "PUT"},
	}, routeTable(t, adminapi.Register))
}
