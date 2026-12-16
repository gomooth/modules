package middleware

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/httpcontext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// seedPermCheck 建种子：用户 201 持 super 角色（全短路）；用户 202 持
// 「viewer」角色（含 GET /admin/rbac/view 路由权限点）；用户 203 无绑定。
func seedPermCheck(t *testing.T) (viewerRoleID uint, viewerUserID, plainUserID uint) {
	t.Helper()
	db, _ := global.Database().Get(dao.DBName())
	// 收窄清理（防跨包并发测试的全表清互踩——仅清本用例种子）
	cleanup := func() {
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id IN (201, 202, 203)")
		db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'permcheck-%')")
		db.Exec("DELETE FROM permissions WHERE path LIKE '/admin/rbac/view%'")
		db.Exec("DELETE FROM roles WHERE title LIKE 'permcheck-%'")
	}
	cleanup()
	t.Cleanup(cleanup)
	// 自持迁移：本包用例需要 rbac 五表（包级 TestMain 不跑模块迁移——
	// internal 包不得 import 根包，表结构由本用例按 model 即 DDL 权威自建）
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{},
		&model.RbacUserPermission{}))
	t.Cleanup(registry.ResetForTest)

	ctx := t.Context()
	// super 保留名可能已存在（其他用例/种子共享）——FirstOrCreate 形态
	superRole, err := dao.NewRole().FirstByTitle(ctx, "super")
	if err != nil {
		superRole = &model.Role{Title: "super", State: 1}
		require.NoError(t, dao.NewRole().Create(ctx, superRole))
	}
	viewerRole := &model.Role{Title: "permcheck-viewer", State: 1}
	require.NoError(t, dao.NewRole().Create(ctx, viewerRole))

	viewPerm := &model.Permission{Type: attr.PermissionTypeAPI, Title: "查看", Method: "GET", Path: "/admin/rbac/view", State: 1}
	require.NoError(t, dao.NewPermission().Create(ctx, viewPerm))

	require.NoError(t, dao.NewRolePermission().Creates(ctx, []*model.RolePermission{
		{RoleID: viewerRole.ID, PermissionID: viewPerm.ID},
	}))
	require.NoError(t, dao.NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{
		{UserID: 201, RoleID: superRole.ID},
		{UserID: 202, RoleID: viewerRole.ID},
	}))
	return viewerRole.ID, 202, 203
}

// newPermCtx 构造带授权用户的 gin 测试上下文（httpcontext 注入形态沿
// pkg http_context 中间件：ContextKey→NewContext(WithUser)）。
func newPermCtx(t *testing.T, userID uint, method, path string) *gin.Context {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(method, path, nil)
	if userID > 0 {
		c.Set(httpcontext.ContextKey, httpcontext.NewContext(
			httpcontext.WithUser(&httpcontext.User{ID: userID, Account: "perm-test"}),
		))
	}
	return c
}

// TestPermCheck 权限校验件行为（super 短路/命中放行/未命中
// strict 拒 403/未命中非 strict 放行/无 user fail-secure 403（对齐 WithRole
// 先例——401 裁决归 JWT 段，本件无 user 一律拒绝）。
func TestPermCheck(t *testing.T) {
	_, _, _ = seedPermCheck(t)

	run := func(userID uint, method, path string) (*gin.Context, bool) {
		c := newPermCtx(t, userID, method, path)
		PermCheck()(c)
		return c, c.IsAborted()
	}

	t.Run("super_短路放行", func(t *testing.T) {
		_, aborted := run(201, "GET", "/admin/rbac/anything-unregistered")
		assert.False(t, aborted, "super 角色应短路放行（含未登记路由）")
	})

	t.Run("命中权限点放行", func(t *testing.T) {
		_, aborted := run(202, "GET", "/admin/rbac/view")
		assert.False(t, aborted, "持有对应权限点应放行")
	})

	t.Run("未命中且strict默认_拒403", func(t *testing.T) {
		c, aborted := run(202, "POST", "/admin/rbac/view")
		assert.True(t, aborted, "未命中权限点（strict 默认开）应拒绝")
		assert.Equal(t, 403, c.Writer.Status())
	})

	t.Run("无user_fail_secure拒403", func(t *testing.T) {
		c, aborted := run(0, "GET", "/admin/rbac/view")
		assert.True(t, aborted, "无授权用户应 fail-secure 拒绝")
		assert.Equal(t, 403, c.Writer.Status())
	})

	t.Run("未登记用户_权限集空_拒403", func(t *testing.T) {
		c, aborted := run(203, "GET", "/admin/rbac/view")
		assert.True(t, aborted, "无绑定用户权限集为空，未命中应拒绝")
		assert.Equal(t, 403, c.Writer.Status())
	})
}

// TestPermCheckNonStrict 未命中+strict=false：放行+告警（fail-open 显式
// 语义方向钉死——）。
func TestPermCheckNonStrict(t *testing.T) {
	seedPermCheck(t)

	t.Cleanup(func() {
		delete(configExtrasForTest(), "strict")
	})
	configExtrasForTest()["strict"] = false

	c := newPermCtx(t, 202, "POST", "/admin/rbac/view")
	PermCheck()(c)
	assert.False(t, c.IsAborted(), "strict=false 时未登记路由放行（显式 fail-open）")
}

// configExtrasForTest 测试取 rbac 模块配置 Extras 的内存态入口。
func configExtrasForTest() map[string]any {
	cfg := config.Current()
	if cfg.Modules == nil {
		cfg.Modules = map[string]config.ModuleConfig{}
	}
	m := cfg.Modules["rbac"]
	if m.Extras == nil {
		m.Extras = map[string]any{}
		cfg.Modules["rbac"] = m
	}
	return m.Extras
}
