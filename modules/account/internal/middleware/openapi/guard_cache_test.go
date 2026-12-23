package openapi

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/cache"
	"server-api/modules/account/internal/dao"
	"server-api/modules/account/internal/helper"
	accountmw "server-api/modules/account/internal/middleware"
	"server-api/modules/account/internal/model"
)

func skipWithoutAppCache(t *testing.T) {
	t.Helper()
	if !config.Current().Data.Cache.Enabled {
		t.Skip("数据缓存未启用（sqlite 开箱形态）——本用例需三方应用缓存")
	}
}

func setOpenAPICache(t *testing.T, cnf config.HTTPCacheConfig) {
	t.Helper()
	orig := global.Config().Server.OpenAPI.Cache
	accountmw.ResetHTTPCacheForTest()
	global.Config().Server.OpenAPI.Cache = cnf
	t.Cleanup(func() {
		global.Config().Server.OpenAPI.Cache = orig
		accountmw.ResetHTTPCacheForTest()
	})
}

type guardCacheEnv struct {
	srv  *httptest.Server
	mr   *miniredis.Miniredis
	runs int
}

func newGuardCacheEnv(t *testing.T, rules ...config.HTTPCacheRule) *guardCacheEnv {
	t.Helper()
	skipWithoutAppCache(t)

	dao.SetupAccountTablesForTest()

	db, err := global.Database().Get("platform")
	require.NoError(t, err)

	ctx := context.Background()
	appIDs := []string{"cache-app-a", "cache-app-b"}
	cleanup := func() {
		db.Unscoped().Where("app_id IN ?", appIDs).Delete(&model.OpenAPP{})
		_ = cache.NewOpenAPP().ClearAll(ctx)
	}
	cleanup()
	t.Cleanup(cleanup)

	require.NoError(t, db.Create(&model.OpenAPP{
		AppID:     "cache-app-a",
		AppSecret: "secret-a",
		State:     attr.OpenAPPStateNormal,
	}).Error)
	require.NoError(t, db.Create(&model.OpenAPP{
		AppID:     "cache-app-b",
		AppSecret: "secret-b",
		State:     attr.OpenAPPStateNormal,
	}).Error)
	require.NoError(t, cache.NewOpenAPP().ClearAll(ctx))

	mr := miniredis.RunT(t)
	setOpenAPICache(t, config.HTTPCacheConfig{
		Enabled:    true,
		Addr:       mr.Addr(),
		DefaultTTL: 60,
		Rules:      rules,
	})

	env := &guardCacheEnv{mr: mr}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(middleware.HttpContext())
	handlers := append(Guard(), func(c *gin.Context) {
		env.runs++
		app, _ := helper.ParseOpenAPP(c)
		appID := ""
		if app != nil {
			appID = app.AppID
		}
		c.String(http.StatusOK, fmt.Sprintf("app=%s item=%s", appID, c.Param("id")))
	})
	router.GET("/app-items/:id", handlers...)

	env.srv = httptest.NewServer(router)
	t.Cleanup(env.srv.Close)
	return env
}

func (e *guardCacheEnv) signedGet(t *testing.T, path, appID, secret string) (int, string) {
	t.Helper()
	ts := fmt.Sprintf("%d", time.Now().Unix())
	nonce := fmt.Sprintf("guard-cache-%d", time.Now().UnixNano())
	sign := helper.Sign(appID, secret, ts, nonce, path, nil, "").Signature

	req, err := http.NewRequest(http.MethodGet, e.srv.URL+path, nil)
	require.NoError(t, err)
	req.Header.Set("App-Id", appID)
	req.Header.Set("Api-Version", helper.Version)
	req.Header.Set("Sign-Type", "sha1")
	req.Header.Set("Timestamp", ts)
	req.Header.Set("Nonce", nonce)
	req.Header.Set("Sign", sign)

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(body)
}

func (e *guardCacheEnv) keys() []string {
	keys := e.mr.Keys()
	sort.Strings(keys)
	return keys
}

func TestGuardCacheTailPerApp(t *testing.T) {
	env := newGuardCacheEnv(t, config.HTTPCacheRule{Path: "/app-items/:id"})

	code1, body1 := env.signedGet(t, "/app-items/7", "cache-app-a", "secret-a")
	code2, body2 := env.signedGet(t, "/app-items/7", "cache-app-a", "secret-a")
	assert.Equal(t, http.StatusOK, code1)
	assert.Equal(t, http.StatusOK, code2)
	assert.Equal(t, "app=cache-app-a item=7", body1)
	assert.Equal(t, body1, body2)
	assert.Equal(t, 1, env.runs)

	code3, body3 := env.signedGet(t, "/app-items/7", "cache-app-b", "secret-b")
	assert.Equal(t, http.StatusOK, code3)
	assert.Equal(t, "app=cache-app-b item=7", body3)
	assert.Equal(t, 2, env.runs)

	assert.Equal(t, []string{
		"httpCache:openapi:GET:/app-items/7:app-id=cache-app-a",
		"httpCache:openapi:GET:/app-items/7:app-id=cache-app-b",
	}, env.keys())
}

func TestGuardCacheTailStoppedAppCannotHit(t *testing.T) {
	env := newGuardCacheEnv(t, config.HTTPCacheRule{Path: "/app-items/:id"})

	code1, body1 := env.signedGet(t, "/app-items/7", "cache-app-a", "secret-a")
	require.Equal(t, http.StatusOK, code1)
	require.Equal(t, "app=cache-app-a item=7", body1)
	require.Equal(t, 1, env.runs)

	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	require.NoError(t, db.Model(&model.OpenAPP{}).
		Where("app_id = ?", "cache-app-a").
		Update("state", attr.OpenAPPStateStopped).Error)
	require.NoError(t, cache.NewOpenAPP().ClearAll(context.Background()))

	code2, body2 := env.signedGet(t, "/app-items/7", "cache-app-a", "secret-a")
	assert.Equal(t, http.StatusForbidden, code2)
	assert.NotContains(t, body2, "item=7")
	assert.Equal(t, 1, env.runs)
}

func TestGuardCacheTailRequiresValidSignature(t *testing.T) {
	env := newGuardCacheEnv(t, config.HTTPCacheRule{Path: "/app-items/:id"})

	code1, body1 := env.signedGet(t, "/app-items/7", "cache-app-a", "secret-a")
	require.Equal(t, http.StatusOK, code1)
	require.Equal(t, "app=cache-app-a item=7", body1)
	require.Equal(t, 1, env.runs)

	code2, body2 := env.signedGet(t, "/app-items/7", "cache-app-a", "secret-b")
	assert.Equal(t, http.StatusUnauthorized, code2)
	assert.NotContains(t, body2, "item=7")
	assert.Equal(t, 1, env.runs)
}

func TestGuardCacheTailMountGate(t *testing.T) {
	mr := miniredis.RunT(t)

	setOpenAPICache(t, config.HTTPCacheConfig{
		Enabled: false,
		Addr:    mr.Addr(),
		Rules:   []config.HTTPCacheRule{{Path: "/app-items/:id"}},
	})
	assert.Len(t, Guard(), 3, "未启用时不应追加缓存件")
	assert.Len(t, GuardWithoutSign(), 3)

	setOpenAPICache(t, config.HTTPCacheConfig{
		Enabled: true,
		Addr:    mr.Addr(),
	})
	assert.Len(t, Guard(), 3, "启用但无规则时不应追加缓存件")
	assert.Len(t, GuardWithoutSign(), 3)

	setOpenAPICache(t, config.HTTPCacheConfig{
		Enabled: true,
		Addr:    mr.Addr(),
		Rules:   []config.HTTPCacheRule{{Path: "/public", Scope: config.HTTPCacheScopePublic}},
	})
	assert.Len(t, Guard(), 3, "只有公开规则时不应追加缓存件")
	assert.Len(t, GuardWithoutSign(), 3)

	setOpenAPICache(t, config.HTTPCacheConfig{
		Enabled: true,
		Addr:    mr.Addr(),
		Rules: []config.HTTPCacheRule{
			{Path: "/public", Scope: config.HTTPCacheScopePublic},
			{Path: "/app-items/:id"},
		},
	})
	assert.Len(t, Guard(), 4, "启用且含受保护规则时应在链尾追加缓存件")
	assert.Len(t, GuardWithoutSign(), 3, "轻链不挂缓存件")
}
