package middleware

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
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

// captureLogs 捕获默认 logger 的 INFO 及以上日志到缓冲（t.Cleanup 恢复缺省）；
// JSON 形态便于按级别断言——拒绝与 fail-open 属设计性告警路径，经缓冲断言
// 留痕，用例输出保持干净。
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	logs := &bytes.Buffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return logs
}

// logHas 缓冲日志中是否存在指定级别（slog 级别名：INFO/WARN/ERROR）且消息含
// 指定子串的记录。
func logHas(logs *bytes.Buffer, level, msgPart string) bool {
	var rec struct {
		Level string `json:"level"`
		Msg   string `json:"msg"`
	}
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		if line == "" {
			continue
		}
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			continue
		}
		if rec.Level == level && strings.Contains(rec.Msg, msgPart) {
			return true
		}
	}
	return false
}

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
		logs := captureLogs(t)
		c, aborted := run(202, "POST", "/admin/rbac/view")
		assert.True(t, aborted, "未命中权限点（strict 默认开）应拒绝")
		assert.Equal(t, 403, c.Writer.Status())
		assert.True(t, logHas(logs, "WARN", "permission check rejected"), "拒绝须告警留痕")
	})

	t.Run("无user_fail_secure拒403", func(t *testing.T) {
		logs := captureLogs(t)
		c, aborted := run(0, "GET", "/admin/rbac/view")
		assert.True(t, aborted, "无授权用户应 fail-secure 拒绝")
		assert.Equal(t, 403, c.Writer.Status())
		assert.True(t, logHas(logs, "WARN", "permission check rejected"), "拒绝须告警留痕")
	})

	t.Run("未登记用户_权限集空_拒403", func(t *testing.T) {
		logs := captureLogs(t)
		c, aborted := run(203, "GET", "/admin/rbac/view")
		assert.True(t, aborted, "无绑定用户权限集为空，未命中应拒绝")
		assert.Equal(t, 403, c.Writer.Status())
		assert.True(t, logHas(logs, "WARN", "permission check rejected"), "拒绝须告警留痕")
	})
}

// TestPermCheckNonStrict 未命中+strict=false：放行+告警（fail-open 显式
// 语义方向钉死——放行不得静默，告警经缓冲断言留痕）。
func TestPermCheckNonStrict(t *testing.T) {
	seedPermCheck(t)

	t.Cleanup(func() {
		delete(configExtrasForTest(), "strict")
	})
	configExtrasForTest()["strict"] = false

	logs := captureLogs(t)
	c := newPermCtx(t, 202, "POST", "/admin/rbac/view")
	PermCheck()(c)
	assert.False(t, c.IsAborted(), "strict=false 时未登记路由放行（显式 fail-open）")
	assert.True(t, logHas(logs, "WARN", "route not covered"), "fail-open 放行须告警留痕（不得静默放行）")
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

// TestIsSelfServiceRoute 本人自助路由判定：放行键 = method + 完整路由模板
// 精确相等。c.FullPath 只在引擎匹配路由后填充（裸 CreateTestContext 恒空），
// 故经真实路由匹配探测；登记态按子测试各自复位（复跑幂等）。
func TestIsSelfServiceRoute(t *testing.T) {
	const (
		profile = "/admin/rbac/profile"
		tokens  = "/admin/account/auth/tokens"
	)
	// probe 以 method 把探测路径（含被请求的 path）挂上引擎后请求 path，
	// 回报处理器内的判定结果；处理器未被触达即致命（否则否定断言空转）。
	probe := func(t *testing.T, method, path string) bool {
		t.Helper()
		gin.SetMode(gin.TestMode)
		r := gin.New()
		var got, reached bool
		h := func(c *gin.Context) { got = isSelfServiceRoute(c); reached = true; c.Status(http.StatusOK) }
		paths := map[string]struct{}{profile: {}, profile + "/": {}, tokens: {}, tokens + "/refresh": {}, path: {}}
		for p := range paths {
			r.Handle(method, p, h)
		}
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(method, path, nil))
		require.True(t, reached, "探测请求 %s %s 须命中已注册路由", method, path)
		return got
	}

	t.Run("内置_profile_仅GET精确模板", func(t *testing.T) {
		assert.True(t, probe(t, http.MethodGet, profile))
		assert.False(t, probe(t, http.MethodPost, profile), "同模板异 method 不命中内置项")
		assert.False(t, probe(t, http.MethodGet, profile+"/"), "尾斜杠是另一模板")
	})

	t.Run("内置_profile_随端口隔离模式取前缀", func(t *testing.T) {
		cfg := config.Current()
		orig := cfg.Server.Admin.Isolation
		cfg.Server.Admin.Isolation = "domain"
		t.Cleanup(func() { cfg.Server.Admin.Isolation = orig })

		assert.True(t, probe(t, http.MethodGet, "/rbac/profile"), "域名隔离下前缀无端口段")
		assert.False(t, probe(t, http.MethodGet, profile), "域名隔离下带端口段的模板不命中")
	})

	t.Run("平台登记位_管理端三元组精确匹配", func(t *testing.T) {
		registry.RegisterSelfServiceRoute(registry.PortAdmin, http.MethodDelete, tokens)
		t.Cleanup(registry.ResetForTest)

		assert.True(t, probe(t, http.MethodDelete, tokens))
		assert.False(t, probe(t, http.MethodDelete, tokens+"/refresh"), "更长模板不命中登记项")
		assert.False(t, probe(t, http.MethodGet, tokens), "同模板异 method 不命中登记项")
	})

	t.Run("平台登记位_非管理端端口不生效", func(t *testing.T) {
		registry.RegisterSelfServiceRoute(registry.PortUser, http.MethodDelete, tokens)
		t.Cleanup(registry.ResetForTest)

		assert.False(t, probe(t, http.MethodDelete, tokens), "用户端端口的登记不得放行管理端请求")
	})

	t.Run("未匹配路由_FullPath空_恒不命中", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, profile, nil)
		require.Empty(t, c.FullPath(), "前置：裸上下文无路由匹配")
		assert.False(t, isSelfServiceRoute(c), "无路由模板不得按 URL 路径放行")
	})
}
