package example_test

import (
	"sort"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"

	"server-api/internal/registry"
	"server-api/modules/example/adminapi"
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

// TestAdminAPIRouteTable 管理端面路由表（admin 缺省路径隔离：URL 带 /admin 段）。
func TestAdminAPIRouteTable(t *testing.T) {
	t.Cleanup(registry.ResetForTest)
	assert.Equal(t, map[string][]string{
		"/admin/example/ping":        {"GET"},
		"/admin/example/stream/demo": {"GET"},
	}, routeTable(t, adminapi.Register))
}
