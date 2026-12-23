package account_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	pkgmw "github.com/gomooth/pkg/http/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/registry"
	"server-api/modules"
	"server-api/modules/account/internal/helper"
	accountmw "server-api/modules/account/internal/middleware"
)

// TestPublicCacheFaceMiddlewareRegistered 用户端与管理端公开缓存面级件按启用态挂载：
// 未启用时缓存件工厂返回 nil，启用后匿名 GET 命中缓存。
func TestPublicCacheFaceMiddlewareRegistered(t *testing.T) {
	for _, port := range []struct {
		name string
		id   registry.Port
		path string
		set  func(config.HTTPCacheConfig)
	}{
		{"user", registry.PortUser, "/user/public/x", func(c config.HTTPCacheConfig) {
			config.Current().Server.User.Cache = c
		}},
		{"admin", registry.PortAdmin, "/admin/public/x", func(c config.HTTPCacheConfig) {
			config.Current().Server.Admin.Cache = c
		}},
	} {
		t.Run(port.name, func(t *testing.T) {
			registry.ResetForTest()
			accountmw.ResetHTTPCacheForTest()
			helper.ResetSessionModeForTest()
			t.Cleanup(registry.ResetForTest)
			t.Cleanup(accountmw.ResetHTTPCacheForTest)
			t.Cleanup(helper.ResetSessionModeForTest)

			origUser, origAdmin := config.Current().Server.User.Cache, config.Current().Server.Admin.Cache
			t.Cleanup(func() {
				config.Current().Server.User.Cache = origUser
				config.Current().Server.Admin.Cache = origAdmin
			})

			mr := miniredis.RunT(t)

			port.set(config.HTTPCacheConfig{Enabled: false})
			modules.RegisterAll()

			// 未启用：缓存件工厂返回 nil。管理端另有审计采集件工厂（调用即启动
			// writer 协程并向释放链登记 flush，用例不复位即逐轮泄漏），全程不调用它
			for _, f := range cacheFactoriesForPort(t, port.id) {
				assert.Empty(t, f(), "%s 端口缓存未启用时缓存件工厂应返回空", port.name)
			}

			port.set(config.HTTPCacheConfig{
				Enabled:    true,
				Addr:       mr.Addr(),
				DefaultTTL: 60,
				Rules: []config.HTTPCacheRule{
					{Path: port.path, Scope: config.HTTPCacheScopePublic},
				},
			})

			gin.SetMode(gin.TestMode)
			r := gin.New()
			r.Use(pkgmw.HttpContext())
			// 只挂本用例关心的缓存件：不经 MountPortMiddlewares——它会调用端口上
			// 全部工厂，管理端的审计采集件工厂随之启动 writer 并登记释放钩子
			for _, f := range cacheFactoriesForPort(t, port.id) {
				for _, h := range f() {
					r.Use(h)
				}
			}

			runs := 0
			r.GET(port.path, func(c *gin.Context) {
				runs++
				c.String(http.StatusOK, fmt.Sprintf("public:%d", runs))
			})

			srv := httptest.NewServer(r)
			t.Cleanup(srv.Close)

			doGet := func() (int, string) {
				resp, err := http.Get(srv.URL + port.path)
				require.NoError(t, err)
				defer func() { _ = resp.Body.Close() }()
				body, err := io.ReadAll(resp.Body)
				require.NoError(t, err)
				return resp.StatusCode, string(body)
			}

			code1, body1 := doGet()
			code2, body2 := doGet()
			assert.Equal(t, http.StatusOK, code1)
			assert.Equal(t, http.StatusOK, code2)
			assert.Equal(t, body1, body2)
			assert.Equal(t, 1, runs)

			keys := mr.Keys()
			sort.Strings(keys)
			assert.Equal(t, []string{"httpCache:" + port.name + ":GET:" + port.path + ":"}, keys)
		})
	}
}

// cacheFactoriesForPort 取端口登记的公开缓存面级件工厂（按工厂函数名识别，避开
// 审计采集件等带生命周期的工厂——调用即启动 writer 协程并登记释放钩子）。
func cacheFactoriesForPort(t *testing.T, port registry.Port) []func() []gin.HandlerFunc {
	t.Helper()
	var out []func() []gin.HandlerFunc
	for _, f := range registry.PortMiddlewares(port) {
		name := runtime.FuncForPC(reflect.ValueOf(f).Pointer()).Name()
		if strings.HasSuffix(name, "PublicCacheMiddleware") {
			out = append(out, f)
		}
	}
	require.NotEmpty(t, out, "%s 端口公开缓存面级件工厂应在册", port)
	return out
}

func TestProtectedRulesMountOnlyOnGuardChain(t *testing.T) {
	registry.ResetForTest()
	accountmw.ResetHTTPCacheForTest()
	helper.ResetSessionModeForTest()
	t.Cleanup(registry.ResetForTest)
	t.Cleanup(accountmw.ResetHTTPCacheForTest)
	t.Cleanup(helper.ResetSessionModeForTest)

	orig := config.Current().Server.User.Cache
	t.Cleanup(func() { config.Current().Server.User.Cache = orig })

	mr := miniredis.RunT(t)

	config.Current().Server.User.Cache = config.HTTPCacheConfig{
		Enabled: true,
		Addr:    mr.Addr(),
		Rules: []config.HTTPCacheRule{
			{Path: "/user/account/items/:id"},
		},
	}

	modules.RegisterAll()

	factories := registry.PortMiddlewares(registry.PortUser)
	require.NotEmpty(t, factories, "user 端口面级件工厂应在册")
	for _, f := range factories {
		assert.Nil(t, f(), "仅配置受保护缓存规则时，端口面级件工厂不应返回任何件")
	}

	withCache := len(helper.UserGuard())
	config.Current().Server.User.Cache = config.HTTPCacheConfig{}
	assert.Equal(t, withCache-1, len(helper.UserGuard()), "关闭缓存后守卫链应少 1 环（链尾缓存件）")
}
