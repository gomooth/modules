package account

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/modules/account/adminapi"
	"server-api/modules/account/userapi"
)

// TestLoginRateLimitMounted 登录限流挂载不变线（生产接线验证）：
// user/admin 两端口公开组各挂两级限流。限额挂载期读取——
// 先压低至 3/2 再注册；同账号连发前 2 次到达 handler（账号不存在 → 认证
// 失败，非 429），第 3 次在 handler 之前即 429（限流先于认证）。
func TestLoginRateLimitMounted(t *testing.T) {
	flushLoginRateLimitKeys(t)
	for _, tc := range []struct {
		name     string
		path     string
		register func(*gin.Engine)
	}{
		{"user", "/user/account/auth/tokens", userapi.Register},
		{"admin", "/admin/account/auth/tokens", adminapi.Register},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// 端口段压低限额（挂载期读取；字段级保存/恢复防泄漏污染）
			section := &config.Current().Server.User.RateLimit
			if tc.name == "admin" {
				section = &config.Current().Server.Admin.RateLimit
			}
			savedEnabled, savedIP, savedAcct := section.Enabled, section.IPPerMinute, section.AccountPerMinute
			t.Cleanup(func() {
				section.Enabled = savedEnabled
				section.IPPerMinute = savedIP
				section.AccountPerMinute = savedAcct
			})
			section.Enabled, section.IPPerMinute, section.AccountPerMinute = nil, int64(3), int64(2)

			gin.SetMode(gin.TestMode)
			router := gin.New()
			// 端口基础链前提（RESTFul 解析依赖 HttpContext 注入的上下文，guard_flow 同款）
			router.Use(middleware.HttpContext())
			tc.register(router)
			srv := httptest.NewServer(router)
			t.Cleanup(srv.Close)

			body := `{"account":"rate-mounted@t.com","password":"whatever"}`
			for i := 1; i <= 2; i++ {
				resp, err := http.Post(srv.URL+tc.path, "application/json", strings.NewReader(body))
				require.NoError(t, err, "真实 HTTP 请求应成功")
				_ = resp.Body.Close()
				assert.NotEqual(t, http.StatusTooManyRequests, resp.StatusCode,
					"第 %d 次登录应到达 handler（账号不存在→认证失败，非限流拒绝）", i)
			}

			resp, err := http.Post(srv.URL+tc.path, "application/json", strings.NewReader(body))
			require.NoError(t, err, "真实 HTTP 请求应成功")
			t.Cleanup(func() { _ = resp.Body.Close() })
			assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode,
				"第 3 次登录应被挂载的账号级限流拒绝（先于认证）")
			assert.Equal(t, "2", resp.Header.Get("X-RateLimit-Limit"), "拒响应来自账号级限流器（限额 2）")
		})
	}
}
