package core

import (
	"context"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
)

// TestBuiltinExcluded 内置精确表 / 前缀表 / 探活后缀：按剥离端口段后的路径判定。
func TestBuiltinExcluded(t *testing.T) {
	yes := []string{
		"/endpoint", "/healthz", "/readyz", "/storage/*filepath", // 平台
		"/ping", "/notify/ping", "/rbac/ping", // 探活本体与模块探活
		"/account/auth/tokens", "/account/auth/tokens/refresh",
		"/account/auth/passwords", // account 认证域
		"/account/oidc/callback", "/account/oidc/providers/public",
		"/account/oidc/providers/:id/authorize", // OIDC 匿名面
		"/rbac/profile",                         // 本人 profile
	}
	no := []string{
		"/rbac/roles", "/account/users", "/account/oidc/providers",
		"/account/oidc/bindings/:id", "/system/versions/current", // 真权限点
		"/endpointx", "/pingx", "/x/pinger", // 子串不误吞
		"/admin",                                           // 端口段整段不是探活
		"/integrations/:id/ping", "/a/b/ping", "/:id/ping", // 深层/带参的 *ping 是业务路由，不是模块探活
	}
	for _, p := range yes {
		assert.True(t, builtinExcluded(p), "应排除 %s", p)
	}
	for _, p := range no {
		assert.False(t, builtinExcluded(p), "不应排除 %s", p)
	}
}

// TestSyncRouteFilter 组合判定：内置 ∪ admin 自助登记项 ∪ 宿主层；异端口登记
// 不入；宿主层可 nil。
func TestSyncRouteFilter(t *testing.T) {
	t.Cleanup(registry.ResetForTest)
	registry.RegisterSelfServiceRoute(registry.PortAdmin, http.MethodGet, "/admin/account/oidc/bindings/me")
	registry.RegisterSelfServiceRoute(registry.PortAdmin, http.MethodGet, "/account/inbox/list") // 域名隔离形态
	registry.RegisterSelfServiceRoute(registry.PortUser, http.MethodGet, "/sync-builtin/ss-on-user")

	f := syncRouteFilter(nil) // 宿主层空
	assert.False(t, f("GET", "/admin/rbac/roles"))
	assert.True(t, f("GET", "/admin/account/oidc/bindings/me"), "admin 自助登记项")
	assert.False(t, f("POST", "/admin/account/oidc/bindings/me"), "同模板异方法不命中")
	assert.False(t, f("GET", "/sync-builtin/ss-on-user"), "异端口登记不入集")
	assert.True(t, f("GET", "/admin/healthz"), "剥离端口段后命中内置表")
	assert.True(t, f("GET", "/healthz"), "域名隔离形态同判")

	// 自助键与判定都按剥离端口段后的路径归一：隔离开关换形态后，存量旧行
	// （另一形态字面量）同样命中退役候选，不逃逸成永久可授予行
	assert.True(t, f("GET", "/account/inbox/list"), "域名隔离形态登记与请求同判")
	assert.True(t, f("GET", "/admin/account/inbox/list"), "目录隔离形态的存量行经归一后命中")

	// 宿主层叠加：宿主未命中不抵消内置；宿主命中独立生效
	f = syncRouteFilter(func(_, path string) bool { return path == "/admin/notify/inbox" })
	assert.True(t, f("GET", "/healthz"), "内置恒生效")
	assert.True(t, f("GET", "/admin/notify/inbox"), "宿主层")
	assert.False(t, f("GET", "/admin/rbac/roles"))
}

// TestSyncPermissionsBuiltinFilters 内置缺省过滤在同步入口生效（零宿主登记）：
// 三类各不建行；存量命中行退役（清绑定、解引用入口、软删）且幂等；不命中
// 内置表的已下线行保留（路由消失不删）；异端口自助登记不影响建行。
func TestSyncPermissionsBuiltinFilters(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{},
		&model.RbacUserPermission{}, &model.Menu{}))

	const (
		probePath = "/healthz"           // ① 平台探活（存量活行，预置绑定与入口）
		gonePing  = "/legacymod/ping"    // 已下线、命中模块探活形态 → 退役
		goneKeep  = "/sync-builtin/gone" // 已下线、不命中 → 保留（路由消失不删）
		deepPing  = "/legacy/deep/ping"  // 已下线、深层 *ping 是业务路由形态 → 保留
		keepPath  = "/sync-builtin/keep" // 真权限点
		ssUser    = "/sync-builtin/ss-on-user"
	)
	probeRows := []string{probePath, gonePing, goneKeep, deepPing, keepPath, ssUser,
		"/admin/account/oidc/bindings/me", "/admin/account/auth/tokens", "/admin/rbac/profile"}
	cleanup := func() {
		db.Exec("DELETE FROM role_permissions WHERE permission_id IN (SELECT id FROM permissions WHERE path IN ?)", probeRows)
		db.Exec("DELETE FROM rbac_user_permissions WHERE permission_id IN (SELECT id FROM permissions WHERE path IN ?)", probeRows)
		db.Exec("DELETE FROM menus WHERE path = '/sync-builtin-menu'")
		db.Exec("DELETE FROM permissions WHERE path IN ?", probeRows)
	}
	cleanup()
	t.Cleanup(cleanup)
	t.Cleanup(registry.ResetForTest)
	t.Cleanup(ResetRouteFilters)
	require.False(t, HasRouteFiltersForTest(), "零宿主登记态")

	// 存量：探活活行 + 角色绑定 + 用户直授 + 页面入口引用；两条已下线行
	probe := &model.Permission{Type: attr.PermissionTypeAPI, Title: "probe", Method: "GET", Path: probePath, State: 1}
	require.NoError(t, db.Create(probe).Error)
	for _, p := range []string{gonePing, goneKeep, deepPing} {
		require.NoError(t, db.Create(&model.Permission{Type: attr.PermissionTypeAPI, Title: "legacy", Method: "GET", Path: p, State: 1}).Error)
	}
	role := &model.Role{Title: "sync-builtin-role", State: 1}
	require.NoError(t, db.Create(role).Error)
	require.NoError(t, db.Create(&model.RolePermission{RoleID: role.ID, PermissionID: probe.ID}).Error)
	require.NoError(t, db.Create(&model.RbacUserPermission{UserID: 43, PermissionID: probe.ID}).Error)
	require.NoError(t, db.Create(&model.Menu{ParentID: 0, Title: "sync-builtin-entry", Type: attr.MenuTypePage,
		Path: "/sync-builtin-menu", PermissionID: probe.ID, Sort: 1, State: 1}).Error)

	mount := func(r *gin.Engine) {
		// 自助登记在挂载期注入（复刻生产时序：命令形态下挂载前登记表为空）
		registry.RegisterSelfServiceRoute(registry.PortAdmin, http.MethodGet, "/admin/account/oidc/bindings/me")
		registry.RegisterSelfServiceRoute(registry.PortUser, http.MethodGet, ssUser) // 异端口，不入集
		r.GET(probePath, func(c *gin.Context) {})                                    // ① 平台探活
		r.GET("/admin/account/oidc/bindings/me", func(c *gin.Context) {})            // ② 自助登记项
		r.GET("/admin/account/auth/tokens", func(c *gin.Context) {})                 // ③ account 匿名面
		r.GET("/admin/rbac/profile", func(c *gin.Context) {})                        // 本人 profile
		r.GET(keepPath, func(c *gin.Context) {})
		r.GET(ssUser, func(c *gin.Context) {}) // 异端口登记不影响管理端建行
	}

	stats, err := SyncPermissions(ctx, mount)
	require.NoError(t, err)
	assert.Equal(t, 2, stats.Created, "仅真权限点建行（keep + 异端口登记路由按管理端形态）")
	assert.Equal(t, int64(2), stats.Retired, "探活存量行与已下线探活行退役")
	assert.Equal(t, int64(2), stats.RetiredBindings, "角色绑定与用户直授清掉")

	var live int64
	for _, p := range []string{probePath, gonePing, "/admin/account/oidc/bindings/me", "/admin/account/auth/tokens", "/admin/rbac/profile"} {
		require.NoError(t, db.Model(&model.Permission{}).Where("path = ? AND deleted_at IS NULL", p).Count(&live).Error)
		assert.Zero(t, live, "不得有活行：%s", p)
	}
	for _, p := range []string{goneKeep, deepPing, keepPath, ssUser} {
		require.NoError(t, db.Model(&model.Permission{}).Where("path = ? AND deleted_at IS NULL", p).Count(&live).Error)
		assert.Equal(t, int64(1), live, "应有活行：%s", p)
	}
	var roleBind, userBind int64
	require.NoError(t, db.Model(&model.RolePermission{}).Where("role_id = ? AND deleted_at IS NULL", role.ID).Count(&roleBind).Error)
	require.NoError(t, db.Model(&model.RbacUserPermission{}).Where("user_id = ? AND deleted_at IS NULL", 43).Count(&userBind).Error)
	assert.Zero(t, roleBind)
	assert.Zero(t, userBind)
	var entry model.Menu
	require.NoError(t, db.Where("path = ?", "/sync-builtin-menu").First(&entry).Error)
	assert.Equal(t, uint(0), entry.PermissionID, "页面入口解引用")

	// 幂等
	stats, err = SyncPermissions(ctx, mount)
	require.NoError(t, err)
	assert.Zero(t, stats.Created)
	assert.Zero(t, stats.Retired, "已退役行不重复退役")
	assert.Zero(t, stats.RetiredBindings)
}
