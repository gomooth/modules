package adminapitest

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/registry"
	"server-api/modules/rbac/internal/middleware"
)

// mountGuarded 在引擎上挂一条受守卫链保护的临时路由（注入 userID 登录用户 +
// PermCheck，与 NewRouter 同款链）：模拟宿主模块（如 account 登出）挂在管理端
// 的本人自助路由；处理器只回 200。
func mountGuarded(r *gin.Engine, userID uint, method, path string) {
	r.Handle(method, path, InjectUser(userID), middleware.PermCheck(), func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})
}

// TestPermCheckProfileForZeroPermissionUser 零权限用户（无任何角色/权限点）
// 请求 profile：本人自助路由不落权限判定，守卫放行并返回其自身的（空）角色
// 与权限集——任何已登录用户都必须能取到自己的 profile，否则前端路由判定
// 数据源对零权限用户不可达。
func TestPermCheckProfileForZeroPermissionUser(t *testing.T) {
	seedGuard(t)

	code, body := Do(NewRouter(812), http.MethodGet, "/admin/rbac/profile", nil)
	require.Equal(t, http.StatusOK, code, "零权限用户的 profile 应按本人自助路由放行，body: %s", body)

	var got struct {
		Roles       []json.RawMessage `json:"roles"`
		Permissions []json.RawMessage `json:"permissions"`
		IsSuper     bool              `json:"isSuper"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &got), "body: %s", body)
	assert.Empty(t, got.Roles, "零权限用户 profile 角色为空")
	assert.Empty(t, got.Permissions, "零权限用户 profile 权限集为空")
	assert.False(t, got.IsSuper)
}

// TestPermCheckUnregisteredAccountRouteForbidden 平台登记位：受守卫保护的登出
// 路由未登记时零权限用户 403；守卫构造之后再登记（method + 完整路由模板），
// 同一请求放行——证明守卫在请求期读取登记表而非构造期快照（宿主模块的登记
// 可能晚于守卫构造）。登记表复位由 seedGuard 的 Cleanup 承担。
func TestPermCheckUnregisteredAccountRouteForbidden(t *testing.T) {
	seedGuard(t)
	// 守卫拒绝属设计性告警路径：捕获到缓冲断言留痕，用例输出保持干净
	logs := captureLogs(t)
	r := NewRouter(812)
	const logout = "/admin/account/auth/tokens"
	mountGuarded(r, 812, http.MethodDelete, logout)

	code, body := Do(r, http.MethodDelete, logout, nil)
	assert.Equal(t, http.StatusForbidden, code, "未登记的登出路由应按权限判定拒绝，body: %s", body)
	assert.True(t, logHas(logs, "WARN", "permission check rejected"), "守卫拒绝须告警留痕")

	registry.RegisterSelfServiceRoute(registry.PortAdmin, http.MethodDelete, logout)
	code, body = Do(r, http.MethodDelete, logout, nil)
	assert.Equal(t, http.StatusOK, code, "守卫构造后登记的本人自助路由应放行，body: %s", body)
}

// TestPermCheckSelfServiceExactMatchOnly 放行键是 method + 完整路由模板精确
// 相等：登记 "/admin/account/auth/tokens" 后，更长模板 "/admin/account/auth/
// tokens/refresh" 与同模板异 method 均不得借登记放行，仍按权限判定 403。
func TestPermCheckSelfServiceExactMatchOnly(t *testing.T) {
	seedGuard(t)
	// 守卫拒绝属设计性告警路径：捕获到缓冲断言留痕，用例输出保持干净
	logs := captureLogs(t)
	r := NewRouter(812)
	const tokens = "/admin/account/auth/tokens"
	mountGuarded(r, 812, http.MethodDelete, tokens)
	mountGuarded(r, 812, http.MethodDelete, tokens+"/refresh")
	mountGuarded(r, 812, http.MethodGet, tokens)
	registry.RegisterSelfServiceRoute(registry.PortAdmin, http.MethodDelete, tokens)

	code, body := Do(r, http.MethodDelete, tokens, nil)
	require.Equal(t, http.StatusOK, code, "对照：登记的三元组本身应放行，body: %s", body)

	logs.Reset()
	code, body = Do(r, http.MethodDelete, tokens+"/refresh", nil)
	assert.Equal(t, http.StatusForbidden, code, "更长模板是另一条路由，不得借登记放行，body: %s", body)
	assert.True(t, logHas(logs, "WARN", "permission check rejected"), "越界模板按权限判定拒绝须告警留痕")

	logs.Reset()
	code, body = Do(r, http.MethodGet, tokens, nil)
	assert.Equal(t, http.StatusForbidden, code, "同模板异 method 不得借登记放行，body: %s", body)
	assert.True(t, logHas(logs, "WARN", "permission check rejected"), "同模板异 method 拒绝须告警留痕")
}

// TestPermCheckSelfServiceStillRequiresIdentity 本人自助放行位于身份校验之后：
// 未登录请求（无注入用户）对内置 profile 与已登记的登出路由一律 403，不得经
// 放行分支到达处理器——放行只服务于已登录用户对自身账号的操作。两条断言分别
// 覆盖内置项与平台登记位，放行分支一旦前移到身份校验之前即红。
func TestPermCheckSelfServiceStillRequiresIdentity(t *testing.T) {
	seedGuard(t)
	// 守卫拒绝属设计性告警路径：捕获到缓冲断言留痕，用例输出保持干净
	logs := captureLogs(t)

	code, body := Do(NewRouter(0), http.MethodGet, "/admin/rbac/profile", nil)
	assert.Equal(t, http.StatusForbidden, code, "未登录请求 profile 须先被身份校验拒绝，body: %s", body)
	assert.True(t, logHas(logs, "WARN", "permission check rejected"), "身份校验拒绝须告警留痕")

	const logout = "/admin/account/auth/tokens"
	registry.RegisterSelfServiceRoute(registry.PortAdmin, http.MethodDelete, logout)
	r := NewRouter(0)
	mountGuarded(r, 0, http.MethodDelete, logout)
	logs.Reset()
	code, body = Do(r, http.MethodDelete, logout, nil)
	assert.Equal(t, http.StatusForbidden, code, "未登录请求已登记的本人自助路由须先被身份校验拒绝，body: %s", body)
	assert.True(t, logHas(logs, "WARN", "permission check rejected"), "身份校验拒绝须告警留痕")
}
