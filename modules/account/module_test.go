// 纯单测范本：零 setup、不读配置、不碰 storage（三档测试约定，与 mooth
// 新模块产物 module_test.go 同形态——模板自带模块对齐产物形态）。
package account_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	pkgmw "github.com/gomooth/pkg/http/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules"
	"server-api/modules/account"
	"server-api/modules/account/adminapi"
	"server-api/modules/account/internal/helper"
	accountmw "server-api/modules/account/internal/middleware"
	"server-api/shared/facepath"
)

// TestModuleReleaseClosesHTTPCacheClients 模块停机释放须关闭并清空各端口的 HTTP
// 缓存 Redis 客户端：客户端按端口惰性建连、进程内复用，不经停机关闭即泄漏连接。
func TestModuleReleaseClosesHTTPCacheClients(t *testing.T) {
	accountmw.ResetHTTPCacheForTest()
	t.Cleanup(accountmw.ResetHTTPCacheForTest)

	// 依赖包缓存件经 global.Log 输出调试日志：静音，保持测试输出干净
	savedLog := global.Log
	global.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	t.Cleanup(func() { global.Log = savedLog })

	mr := miniredis.RunT(t)
	cnf := config.HTTPCacheConfig{Enabled: true, Addr: mr.Addr(), DefaultTTL: 60}

	// 经缓存件的真实请求触发惰性建连：用户端与管理端各登记一个客户端
	gin.SetMode(gin.TestMode)
	for _, port := range []string{"user", "admin"} {
		mw, ok := accountmw.HTTPCacheForPublic(port, withPublicCacheRule(cnf))
		require.True(t, ok)
		r := gin.New()
		r.Use(pkgmw.HttpContext(), mw)
		r.GET("/x", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/x", nil))
		require.Equal(t, http.StatusOK, w.Code)
	}
	require.Equal(t, 2, accountmw.HTTPCacheClientCountForTest(), "构造自证：两个端口各登记一个客户端")

	require.NoError(t, account.Module.Release(context.Background()))

	assert.Zero(t, accountmw.HTTPCacheClientCountForTest(), "释放后登记表应已清空")
	// 已关闭的客户端再执行命令即报错（连接池已关）：以同一端口配置重新请求
	// 会取到新客户端并照常工作，间接证明旧客户端已不在登记表
	mw, ok := accountmw.HTTPCacheForPublic("user", withPublicCacheRule(cnf))
	require.True(t, ok)
	r := gin.New()
	r.Use(pkgmw.HttpContext(), mw)
	r.GET("/x", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/x", nil))
	assert.Equal(t, http.StatusOK, w.Code, "释放后新建的客户端应可用")

	require.NoError(t, account.Module.Release(context.Background()), "重复释放应成功")
}

// withPublicCacheRule 返回带一条 /x 公开规则的配置副本。
func withPublicCacheRule(cnf config.HTTPCacheConfig) config.HTTPCacheConfig {
	cnf.Rules = []config.HTTPCacheRule{{Path: "/x", Scope: config.HTTPCacheScopePublic}}
	return cnf
}

// TestModuleRegisteredViaManifest 验证清单装配链路：RegisterAll 幂等、
// Facade 单例就位。
func TestModuleRegisteredViaManifest(t *testing.T) {
	// RegisterAll 装配的模块可能登记 registry 注入位（如市场模块的角色段），
	// 注册态不清理会泄漏到同包下一轮迭代的「默认态」断言——注册即挂清理。
	t.Cleanup(registry.ResetForTest)

	modules.RegisterAll()
	modules.RegisterAll() // 幂等：重复登记不 panic

	assert.NotNil(t, account.Facade)
}

// TestOpenapiFaceMiddlewareRegistered 装配清单注册验证：RegisterAll 后
// openapi 端口面级件工厂在册（幂等键接线；注册态清理防泄漏）。
func TestOpenapiFaceMiddlewareRegistered(t *testing.T) {
	t.Cleanup(registry.ResetForTest)

	modules.RegisterAll()

	factories := registry.PortMiddlewares(registry.PortOpenAPI)
	require.NotEmpty(t, factories, "openapi 端口面级件工厂应在册（account 幂等件注册）")
}

// TestRegisterDeclaresAdminSelfServiceRoutes 挂载期登记验证：auth 域路由挂载
// 即登记登出与本人改密为管理端本人自助路由（与路由定义同一表达式、挂载期
// 求值；注册态清理防泄漏）。
func TestRegisterDeclaresAdminSelfServiceRoutes(t *testing.T) {
	t.Cleanup(registry.ResetForTest)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	adminapi.Register(r)

	assert.ElementsMatch(t, []registry.SelfServiceRoute{
		{Port: registry.PortAdmin, Method: http.MethodDelete, Path: facepath.Prefix("admin", "account") + "/auth/tokens"},
		{Port: registry.PortAdmin, Method: http.MethodPut, Path: facepath.Prefix("admin", "account") + "/auth/passwords"},
	}, registry.SelfServiceRoutes(registry.PortAdmin), "登出与本人改密登记为管理端自助路由")
}

// TestOIDCModuleConfigWiredViaRegister 门控接线守护（登记→解析→读取全环）：
// Module.Register() 登记 account 私有段声明式结构体后，真实 config.Load 解析
// [modules.account.oidc] 段能被 helper.OIDCEnabled() 读出。经 Module.Register()
// 触发、不直调 registerModuleConfig()——直调则删 Register 内调用点用例不红，
// 与守护目的相悖；直写内存态的用例（helper 读侧三态、routes_test 翻转夹具）
// 只测读侧，本用例补「Register 确实登记」一环。config.Load 不替换当前生效
// 配置，Swap 进 Swap 出还原。
func TestOIDCModuleConfigWiredViaRegister(t *testing.T) {
	t.Cleanup(registry.ResetForTest)

	account.Module.Register()

	dir := t.TempDir()
	onFile := filepath.Join(dir, "cfg-on.toml")
	require.NoError(t, os.WriteFile(onFile, []byte("[modules.account.oidc]\nenabled = true\n"), 0o600))
	offFile := filepath.Join(dir, "cfg-off.toml")
	require.NoError(t, os.WriteFile(offFile, []byte(""), 0o600))

	prev := config.Current()
	t.Cleanup(func() { config.Swap(prev) })

	loaded, err := config.Load([]string{onFile}, config.LoadOptions{DisableDotenv: true})
	require.NoError(t, err)
	config.Swap(loaded.Config)
	assert.True(t, helper.OIDCEnabled(), "Register 登记结构体后，[modules.account.oidc] enabled=true 应读出开启")

	loaded, err = config.Load([]string{offFile}, config.LoadOptions{DisableDotenv: true})
	require.NoError(t, err)
	config.Swap(loaded.Config)
	assert.False(t, helper.OIDCEnabled(), "无 [modules.account.oidc] 段应读出缺省关")
}
