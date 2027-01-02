package account

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
)

// idemTestEnv 幂等面级件端到端环境：配置门控 + 工厂构造 + 回声路由。
// 键清理：幂等记录落全局 Redis（派生 db），用例自清（进程内共享纪律）。
func idemTestEnv(t *testing.T) *httptest.Server {
	t.Helper()

	cnf := &config.Current().Server.OpenAPI.Idempotency
	savedEnabled, savedWindow := cnf.Enabled, cnf.WindowSeconds
	cnf.Enabled, cnf.WindowSeconds = true, 3600
	t.Cleanup(func() {
		cnf.Enabled, cnf.WindowSeconds = savedEnabled, savedWindow
		// 键自清（幂等记录/在途键）
		client, err := global.Redis().Get(global.RedisDefault)
		if err == nil {
			ctx := context.Background()
			keys, _ := client.Keys(ctx, "idem:*:idem-e2e-app:*").Result()
			if len(keys) > 0 {
				_ = client.Del(ctx, keys...).Err()
			}
		}
	})

	mws := openapiFaceMiddleware()
	require.NotEmpty(t, mws, "Redis 启用环境应返回幂等件（重档装配前提）")

	gin.SetMode(gin.TestMode)
	r := gin.New()
	// 面路由前提：端口基础链的协议级中间件（响应渲染依赖 HttpContext 注入）
	r.Use(middleware.HttpContext())
	handlers := append(mws, func(c *gin.Context) {
		c.String(http.StatusOK, "idem-ok")
	})
	r.POST("/idem-demo", handlers...)

	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return srv
}

// doIdemRequest 发带幂等键的 POST。
func doIdemRequest(t *testing.T, srv *httptest.Server, key, body string) *http.Response {
	t.Helper()

	req, err := http.NewRequest(http.MethodPost, srv.URL+"/idem-demo", strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("App-Id", "idem-e2e-app")
	req.Header.Set("Idempotency-Key", key)

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// TestOpenapiIdempotencyEndToEnd 同键同 body 二次请求回放首个响应；
// 同键异 body → 409 + 域码 10601（渲染经模块 helper：词条翻译 + X-Error-Code）。
func TestOpenapiIdempotencyEndToEnd(t *testing.T) {
	srv := idemTestEnv(t)

	w1 := doIdemRequest(t, srv, "k1", `{"data":"x"}`)
	require.Equal(t, http.StatusOK, w1.StatusCode)
	b1, err := io.ReadAll(w1.Body)
	require.NoError(t, err)

	w2 := doIdemRequest(t, srv, "k1", `{"data":"x"}`)
	assert.Equal(t, http.StatusOK, w2.StatusCode)
	b2, err := io.ReadAll(w2.Body)
	require.NoError(t, err)
	assert.Equal(t, b1, b2, "回放应与首个响应逐字节一致")

	w3 := doIdemRequest(t, srv, "k1", `{"data":"different"}`)
	assert.Equal(t, http.StatusConflict, w3.StatusCode, "同键异指纹应 409")
	assert.Equal(t, "10601", w3.Header.Get("Error-Code"), "指纹冲突走域码 10601")
}

// TestOpenapiIdempotencyDisabledPassthrough enabled=false：直通不触 Redis。
func TestOpenapiIdempotencyDisabledPassthrough(t *testing.T) {
	cnf := &config.Current().Server.OpenAPI.Idempotency
	savedEnabled, savedWindow := cnf.Enabled, cnf.WindowSeconds
	cnf.Enabled, cnf.WindowSeconds = false, 3600
	t.Cleanup(func() {
		cnf.Enabled, cnf.WindowSeconds = savedEnabled, savedWindow
	})

	mws := openapiFaceMiddleware()
	require.NotEmpty(t, mws, "件构造与门控解耦（enabled 每请求读）")

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.HttpContext())
	handlers := append(mws, func(c *gin.Context) { c.String(http.StatusOK, "passthrough") })
	r.POST("/idem-demo", handlers...)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	w := doIdemRequest(t, srv, "k-off", `{"data":"x"}`)
	assert.Equal(t, http.StatusOK, w.StatusCode)

	client, err := global.Redis().Get(global.RedisDefault)
	if err == nil {
		keys, _ := client.Keys(context.Background(), "idem:*:idem-e2e-app:*").Result()
		assert.Empty(t, keys, "关停态不应产生任何幂等键")
	}
}

// TestOpenapiIdempotencySkipsServerError 5xx 不入缓存：瞬时 500 不锁死
// 同键重试（重试重新执行业务——5xx 响应不回放）。
func TestOpenapiIdempotencySkipsServerError(t *testing.T) {
	cnf := &config.Current().Server.OpenAPI.Idempotency
	savedEnabled, savedWindow := cnf.Enabled, cnf.WindowSeconds
	cnf.Enabled, cnf.WindowSeconds = true, 3600
	t.Cleanup(func() {
		cnf.Enabled, cnf.WindowSeconds = savedEnabled, savedWindow
	})

	mws := openapiFaceMiddleware()
	require.NotEmpty(t, mws)

	calls := 0
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.HttpContext())
	handlers := append(mws, func(c *gin.Context) {
		calls++
		if calls == 1 {
			c.String(http.StatusInternalServerError, "boom")
			return
		}
		c.String(http.StatusOK, "recovered")
	})
	r.POST("/idem-demo", handlers...)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	w1 := doIdemRequest(t, srv, "k-5xx", `{"data":"x"}`)
	require.Equal(t, http.StatusInternalServerError, w1.StatusCode)

	w2 := doIdemRequest(t, srv, "k-5xx", `{"data":"x"}`)
	assert.Equal(t, http.StatusOK, w2.StatusCode, "瞬时 500 后同键重试应重新执行业务（非回放 500）")
	assert.Equal(t, 2, calls)
}
