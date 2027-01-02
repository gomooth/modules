package httpserver

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/testhelper"
)

func assertSecurityHeaders(t *testing.T, h http.Header, how string) {
	t.Helper()
	assert.Equal(t, "nosniff", h.Get("X-Content-Type-Options"), how)
	assert.Equal(t, "DENY", h.Get("X-Frame-Options"), how)
	assert.Equal(t, "default-src 'none'; frame-ancestors 'none'", h.Get("Content-Security-Policy"), how)
}

// TestSecurityHeadersOnJSONAndPreflight JSON 响应与 CORS 预检应答都带三个安全头。
// 预检请求（OPTIONS + Origin + Access-Control-Request-Method）由 CORS 中间件
// 直接应答并中止后续处理：安全头须在该应答写出前就位，所以 SecurityHeaders
// 挂在 CORS 之外层（生产链位次由 TestSetupMiddlewareChainShape 锁定）。
// 响应头经真实 HTTP 请求取得（doRealRequest）：Recorder 不冻结头图，验证不了
// 客户端实际收到的头。
func TestSecurityHeadersOnJSONAndPreflight(t *testing.T) {
	require.NoError(t, testhelper.SetupTest()) // CORS("user") 读配置与环境
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(SecurityHeaders())
	r.Use(CORS("user"))
	r.GET("/probe", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })

	wantStatus := map[string]int{
		http.MethodGet:     http.StatusOK,
		http.MethodOptions: http.StatusNoContent,
	}
	for _, method := range []string{http.MethodGet, http.MethodOptions} {
		req, err := http.NewRequest(method, "/probe", nil)
		require.NoError(t, err, "构造请求应成功")
		req.Header.Set("Origin", "https://example.com")
		req.Header.Set("Access-Control-Request-Method", http.MethodGet)

		resp := doRealRequest(t, r, req)

		// 应答路径前置条件：GET 到达处理器，OPTIONS 由 CORS 中间件按预检
		// 应答——未被按预检处理时 OPTIONS 落到路由层得 404，头由外层件照常
		// 设置，下面对预检应答的断言就落了空
		require.Equal(t, wantStatus[method], resp.StatusCode, "%s 的应答路径应与预期一致", method)
		assertSecurityHeaders(t, resp.Header, method)
	}
}

// TestSecurityHeadersOnStaticFile 静态文件响应带三个安全头。
func TestSecurityHeadersOnStaticFile(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x"), 0o644))
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(SecurityHeaders())
	r.Static("/storage", dir)

	req, err := http.NewRequest(http.MethodGet, "/storage/a.txt", nil)
	require.NoError(t, err, "构造请求应成功")

	resp := doRealRequest(t, r, req)

	require.Equal(t, http.StatusOK, resp.StatusCode)
	assertSecurityHeaders(t, resp.Header, "静态文件")
}
