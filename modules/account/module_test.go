// 纯单测范本：零 setup、不读配置、不碰 storage（三档测试约定，与 mooth
// 新模块产物 module_test.go 同形态——模板自带模块对齐产物形态）。
package account_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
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
	accountmw "server-api/modules/account/internal/middleware"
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
