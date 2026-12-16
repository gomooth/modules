package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/httpcontext"
	"github.com/gomooth/xerror/xcode"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
)

// useAdminSessionRedis 用 miniredis 顶替管理端会话客户端（封禁标记的存取
// 用例装配），原值经 t.Cleanup 还原，返回 miniredis 实例供键级断言。
func useAdminSessionRedis(t *testing.T) *miniredis.Miniredis {
	t.Helper()
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	saved := global.AdminSessionStoreClient
	global.AdminSessionStoreClient = client
	t.Cleanup(func() {
		global.AdminSessionStoreClient = saved
		_ = client.Close()
	})
	return mr
}

// TestBlockUnblockLifecycle 封禁标记生命周期：Block 后本用户命中、其他用户
// 不命中；键 TTL 覆盖无状态 access 的残余有效窗口（access 寿命 + 验签宽限，
// 上界另加 5s 容差吸收 miniredis 的秒级精度）；Unblock 后不再命中且键已删。
func TestBlockUnblockLifecycle(t *testing.T) {
	mr := useAdminSessionRedis(t)
	ctx := context.Background()

	BlockAdminUser(ctx, 7)
	assert.True(t, IsAdminUserBlocked(ctx, 7), "Block 后本用户应命中封禁标记")
	assert.False(t, IsAdminUserBlocked(ctx, 8), "其他用户不应命中封禁标记")

	key := fmt.Sprintf("account:admin:blocked:%d", 7)
	require.True(t, mr.Exists(key), "Block 后应写入封禁键")
	ttl := mr.TTL(key)
	assert.GreaterOrEqual(t, ttl, AccessTokenTTL(), "键 TTL 不应短于 access 寿命")
	assert.LessOrEqual(t, ttl, AccessTokenTTL()+JWTOption().Leeway()+5*time.Second,
		"键 TTL 应为 access 寿命加验签宽限（标记只需盖过已签发 access 的残余窗口）")

	UnblockAdminUser(ctx, 7)
	assert.False(t, IsAdminUserBlocked(ctx, 7), "Unblock 后不应再命中封禁标记")
	assert.False(t, mr.Exists(key), "Unblock 应删除封禁键")
}

// TestBlockDegradesWithoutRedis Redis 未装配的降级形态：Block/Unblock 直通
// 不 panic，查询恒按未封禁（可用性优先——登录/刷新防线仍在数据库状态）。
func TestBlockDegradesWithoutRedis(t *testing.T) {
	saved := global.AdminSessionStoreClient
	global.AdminSessionStoreClient = nil
	t.Cleanup(func() { global.AdminSessionStoreClient = saved })

	ctx := context.Background()
	assert.NotPanics(t, func() { BlockAdminUser(ctx, 9) }, "Redis 未装配时 Block 不应 panic")
	assert.NotPanics(t, func() { UnblockAdminUser(ctx, 9) }, "Redis 未装配时 Unblock 不应 panic")
	assert.False(t, IsAdminUserBlocked(ctx, 9), "Redis 未装配时查询应按未封禁降级")
}

// TestBlockedUserGuardRejects 封禁段拒绝与放行：登录身份在上下文（沿用守卫
// 链 JWT 段写好的形态），Block 后封禁段 401 且业务码为 xcode.Unauthorized；
// Unblock 后同身份放行不中止。
func TestBlockedUserGuardRejects(t *testing.T) {
	useAdminSessionRedis(t)
	gin.SetMode(gin.TestMode)

	// newCtx 构造带登录身份的测试上下文（守卫链前段已验签写好身份，此处
	// 直接写入同一存储键——与 UserFromContext 的读取路径一致）
	newCtx := func() (*gin.Context, *httptest.ResponseRecorder) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/admin/account/users", nil)
		c.Set(httpcontext.ContextKey, httpcontext.NewContext(httpcontext.WithUser(
			&httpcontext.User{ID: 7, Account: "blocked-guard"})))
		return c, w
	}

	ctx := context.Background()
	BlockAdminUser(ctx, 7)

	c, w := newCtx()
	blockedUserGuard()(c)
	assert.True(t, c.IsAborted(), "封禁用户的请求应被中止")
	assert.Equal(t, http.StatusUnauthorized, w.Code, "封禁命中应返回 401")
	var body struct {
		Code int `json:"code"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), "封禁拒绝应返回 JSON 错误体")
	assert.Equal(t, xcode.Unauthorized.Code(), body.Code, "响应体业务码应为 xcode.Unauthorized")

	UnblockAdminUser(ctx, 7)
	c2, _ := newCtx()
	blockedUserGuard()(c2)
	assert.False(t, c2.IsAborted(), "解封后同身份请求不应再被中止")
}
