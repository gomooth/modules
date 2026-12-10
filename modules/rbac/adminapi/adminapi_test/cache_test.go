package adminapitest

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/dao"
)

// TestHTTPMenuCreateVisibleImmediately 新建菜单后管理面菜单树立即可见
// （Create 写路径失效全树缓存——缓存期新建读旧值属历史缺陷行为；
// 原服务层用例迁 HTTP 层）。
func TestHTTPMenuCreateVisibleImmediately(t *testing.T) {
	if !config.Current().Data.Cache.Enabled {
		t.Skip("cache 未启用（sqlite 开箱形态）——缓存行为用例需 Cache 组件")
	}
	r := superRouter(t)
	db, _ := global.Database().Get(dao.DBName())
	cleanup := func() {
		db.Exec("DELETE FROM menus WHERE title = 'httptest-cache-menu'")
	}
	cleanup()
	t.Cleanup(cleanup)

	code, body := Do(r, http.MethodPost, "/admin/rbac/menus", map[string]any{
		"parentId": 0, "title": "httptest-cache-menu", "type": attr.MenuTypeDirectory, "sort": 9, "state": 1,
	})
	require.Equal(t, http.StatusCreated, code, "新建菜单应成功，body: %s", body)

	code, body = Do(r, http.MethodGet, "/admin/rbac/menus", nil)
	require.Equal(t, http.StatusOK, code, "读菜单树应成功，body: %s", body)
	assert.Contains(t, body, "httptest-cache-menu", "新建菜单应立即出现在菜单树中")
}
