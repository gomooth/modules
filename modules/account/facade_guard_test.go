package account

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/httpcontext"
	"github.com/gomooth/pkg/http/jwt"
	"github.com/gomooth/pkg/http/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/helper"
	"server-api/modules/account/internal/model"
)

// TestAdminGuardInjectedSection 管理端守卫角色段登记位（链形状契约）：
// 出厂链长度与形态不变；登记的角色校验件占角色段——起始位恒为链中第 6 件
// （受保护标记、RESTFul、JWT、面绑定 faceGuard、封禁段之后），每多登记一件链长加一；
// 复位后回出厂形态。
func TestAdminGuardInjectedSection(t *testing.T) {
	// 注册即挂清理：消除复跑迭代间的跑序耦合（测试专用复位；生产禁用）
	t.Cleanup(registry.ResetForTest)

	gin.SetMode(gin.TestMode)
	newCtx := func() *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/admin/account/users", nil)
		return c
	}

	base := helper.AdminGuard()
	baseLen := len(base)
	require.GreaterOrEqual(t, baseLen, 6, "守卫链应至少含受保护标记/RESTFul/JWT/面绑定/封禁段/角色段六件")
	assert.Empty(t, registry.AdminRoleChecks(), "默认态不应有登记")

	// 登记一件：替换出厂角色段，链长度不变
	var hit bool
	registry.RegisterAdminRoleCheck(func() gin.HandlerFunc {
		return func(c *gin.Context) { hit = true; c.AbortWithStatus(200) }
	})

	chain := helper.AdminGuard()
	require.Len(t, chain, baseLen, "登记一件：替换出厂角色段，链长度应不变")
	chain[5](newCtx())
	assert.True(t, hit, "登记件应位于角色段位（链中第 6 件）且可执行")

	// 再登记一件：链长加一，两件按注册序占第 6、7 位（index 5、6，首环为受保护路由标记）
	var secondHit bool
	registry.RegisterAdminRoleCheck(func() gin.HandlerFunc {
		return func(c *gin.Context) { secondHit = true }
	})

	two := helper.AdminGuard()
	require.Len(t, two, baseLen+1, "每多登记一件角色校验件，链长加一")
	hit = false
	two[5](newCtx())
	assert.True(t, hit, "先登记的校验件位于第 6 件")
	two[6](newCtx())
	assert.True(t, secondHit, "后登记的校验件紧随其后（第 7 件）")

	// 复位后回出厂形态：链长度恢复且第 6 位（index 5，首环为受保护路由标记）不再是登记件（hit 不再触发）
	registry.ResetForTest()
	restored := helper.AdminGuard()
	require.Len(t, restored, baseLen, "复位后链长度恢复出厂")

	hit = false
	restored[5](newCtx())
	assert.False(t, hit, "复位后角色段回出厂 WithRole（非登记件）")
}

// TestAdminGuardComposesRoleChecks 管理端守卫角色段组合（真实 HTTP）：
// 登记的角色校验件按注册序全部挂载、任一拒绝即止；未登记走出厂超管角色
// 校验；登记非空时出厂校验不叠加。
func TestAdminGuardComposesRoleChecks(t *testing.T) {
	// 注册即挂清理：消除复跑迭代间的跑序耦合（测试专用复位；生产禁用）
	t.Cleanup(registry.ResetForTest)
	helper.ResetSessionModeForTest()
	t.Cleanup(helper.ResetSessionModeForTest)

	gin.SetMode(gin.TestMode)
	// order 由服务端处理协程追加、测试主协程读取，二者无显式同步：依赖
	// httptest.Server.Close 的 happens-before 边——Close 等待在途请求处理
	// 协程退出后才返回，其后的读取（status 返回后的断言）安全
	var order []string
	pass := func(name string) func() gin.HandlerFunc {
		return func() gin.HandlerFunc {
			return func(c *gin.Context) {
				order = append(order, name)
				c.Next()
			}
		}
	}
	deny := func(name string) func() gin.HandlerFunc {
		return func() gin.HandlerFunc {
			return func(c *gin.Context) {
				order = append(order, name)
				c.AbortWithStatus(http.StatusForbidden)
			}
		}
	}
	token := func(roles ...httpcontext.IRole) string {
		tk, err := jwt.NewTokenBuilder([]byte(global.Config().App.Secret), httpcontext.User{
			ID:      1,
			Account: "compose-admin",
			Roles:   roles,
		}).WithExtendData("face", "admin").WithExpiration(time.Hour).Build()
		require.NoError(t, err)
		str, err := tk.ToString(context.Background())
		require.NoError(t, err)
		return str
	}
	superToken := token(attr.RoleUser, attr.RoleSuper)
	userToken := token(attr.RoleUser)
	status := func(token string) int {
		router := gin.New()
		router.Use(middleware.HttpContext())
		router.Group("/admin/compose", helper.AdminGuard()...).GET("", func(c *gin.Context) {
			c.Status(http.StatusOK)
		})
		srv := httptest.NewServer(router)
		defer srv.Close()

		req, err := http.NewRequest(http.MethodGet, srv.URL+"/admin/compose", nil)
		require.NoError(t, err)
		req.Header.Set(jwt.AuthorizationHeaderKey, jwt.AuthorizationValue(token))
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
		return resp.StatusCode
	}

	t.Run("未登记走出厂默认：超管放行、仅普通用户拒绝", func(t *testing.T) {
		registry.ResetForTest()
		order = nil

		assert.Equal(t, http.StatusOK, status(superToken))
		assert.Equal(t, http.StatusForbidden, status(userToken))
	})

	t.Run("两件都通过才放行且按注册序执行", func(t *testing.T) {
		registry.ResetForTest()
		order = nil

		registry.RegisterAdminRoleCheck(pass("a"))
		registry.RegisterAdminRoleCheck(pass("b"))

		assert.Equal(t, http.StatusOK, status(superToken))
		assert.Equal(t, []string{"a", "b"}, order)
	})

	t.Run("任一拒绝即止", func(t *testing.T) {
		registry.ResetForTest()
		order = nil

		registry.RegisterAdminRoleCheck(pass("a"))
		registry.RegisterAdminRoleCheck(deny("b"))

		assert.Equal(t, http.StatusForbidden, status(superToken))
		assert.Equal(t, []string{"a", "b"}, order)

		registry.ResetForTest()
		order = nil

		registry.RegisterAdminRoleCheck(deny("a"))
		registry.RegisterAdminRoleCheck(pass("b"))

		assert.Equal(t, http.StatusForbidden, status(superToken))
		assert.Equal(t, []string{"a"}, order, "拒绝后后续件不再执行")
	})

	t.Run("登记非空时出厂默认不叠加", func(t *testing.T) {
		registry.ResetForTest()
		order = nil

		registry.RegisterAdminRoleCheck(pass("injected"))

		assert.Equal(t, http.StatusOK, status(userToken), "只持普通用户角色的账号经登记件放行即通过（出厂超管校验不叠加）")
		assert.Equal(t, []string{"injected"}, order)
	})
}

// TestFacadeGuardFactories facade 鉴权组合件工厂出口：
// 四个出口经 facade 转发模块内组合单点，返回非空中间件链。
func TestFacadeGuardFactories(t *testing.T) {
	assert.NotEmpty(t, Facade.UserGuard())
	assert.NotEmpty(t, Facade.AdminGuard())
	assert.NotEmpty(t, Facade.OpenapiAuth())
	assert.NotEmpty(t, Facade.OpenapiAuthWithoutSign())
}

// TestFacadeParseOpenAPP 三方应用上下文解析剥密钥（AppSecret
// 永不出模块——OpenAPPBrief 无 Secret 字段即编译期保证）。
func TestFacadeParseOpenAPP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set(helper.OpenAPPIDKey, &model.OpenAPP{
		AppID:     "app-1",
		AppSecret: "s3cret",
		State:     attr.OpenAPPStateNormal,
	})

	brief, err := Facade.ParseOpenAPP(c)
	assert.NoError(t, err)
	assert.Equal(t, "app-1", brief.AppID)
	// int8 值域（attr.OpenAPPState 含负值态 Forbidden=-2/Stopped=-1——
	// uint8 会把负半域回绕 254/255）
	assert.Equal(t, int8(attr.OpenAPPStateNormal), brief.State)
}

// TestFacadeParseOpenAPPMissing 未经鉴权链的上下文：返回零值不报错
// （对齐既有 helper.ParseOpenAPP 语义——无键=(nil, nil)）。
func TestFacadeParseOpenAPPMissing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	brief, err := Facade.ParseOpenAPP(c)
	assert.NoError(t, err)
	assert.Empty(t, brief.AppID)
}

// TestHasAnyRoleUnknownRoleFailSecure 未知角色名的安全侧语义：返回
// false + Warn（曾折叠为 RoleUser——调用方问「有无 editor 角色」实答
// 「有无 user 角色」，fail-open 陷阱；跨模块消费方传自定义角色名时语义
// 反转，行为变更记 CHANGELOG）。已知角色名行为不变。
func TestHasAnyRoleUnknownRoleFailSecure(t *testing.T) {
	flushLoginRateLimitKeys(t)
	ctx := context.Background()
	account := "hasanyrole-unknown-t@t.com"
	createGuardFlowUser(t, account, "role-pass-123", "角色判定测试", int8(RoleUser))

	var userID int64
	db, _ := global.Database().Get("platform")
	require.NoError(t, db.Raw("SELECT id FROM users WHERE account = ?", account).Scan(&userID).Error)
	require.NotZero(t, userID)

	// 已知角色：行为不变
	ok, err := Facade.HasAnyRole(ctx, userID, "user")
	require.NoError(t, err)
	assert.True(t, ok, "已知角色 user 判定不变")

	ok, err = Facade.HasAnyRole(ctx, userID, "super")
	require.NoError(t, err)
	assert.False(t, ok, "无 super 角色应 false")

	// 未知角色：fail-secure（曾折叠 RoleUser 即 true）
	ok, err = Facade.HasAnyRole(ctx, userID, "editor")
	require.NoError(t, err)
	assert.False(t, ok, "未知角色名应按无匹配处理（fail-secure），不得折叠为 user")

	// 混合已知未知：已知仍生效
	ok, err = Facade.HasAnyRole(ctx, userID, "editor", "user")
	require.NoError(t, err)
	assert.True(t, ok, "混合列表里已知角色仍生效")
}
