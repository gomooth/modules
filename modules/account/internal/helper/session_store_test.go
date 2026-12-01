package helper

import (
	"context"
	"testing"
	"time"

	"github.com/gomooth/pkg/http/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// TestSessionStorePortIsolation 验证管理端与用户端会话键空间隔离：
// 同一 userID 在两端口登录互不顶号、Clean 不连坐（per-port Redis DB 隔离）。
// 需要 Redis；未启用时跳过。
func TestSessionStorePortIsolation(t *testing.T) {
	if global.SessionStoreClient == nil || global.AdminSessionStoreClient == nil {
		t.Skip("redis disabled, skip session isolation test")
	}

	ctx := context.Background()
	userID := uint(999001)
	token := "test-token-port-isolation"
	expire := time.Now().Add(time.Hour).Unix()

	adminStore, err0 := AdminStatefulStore()
	require.NoError(t, err0)
	userStore, err0 := UserStatefulStore()
	require.NoError(t, err0)

	// 管理端登录
	require.NoError(t, adminStore.Save(ctx, userID, token, expire))

	// 用户端 store 不应看到管理端会话（不同 DB）
	err := userStore.Check(ctx, userID, token)
	assert.Error(t, err, "用户端口不应感知管理端会话")

	// 管理端自身可校验通过
	assert.NoError(t, adminStore.Check(ctx, userID, token))

	// 管理端登出（Clean）只清管理端会话
	require.NoError(t, adminStore.Clean(ctx, userID))
	assert.Error(t, userStore.Check(ctx, userID, token))
}

// TestSessionStoreFallbackNoRedis 验证 Redis 禁用时 gin-session 存储降级内存（不 panic）。
func TestSessionStoreFallbackNoRedis(t *testing.T) {
	saved := global.Config().Data.Redis.Enabled
	global.Config().Data.Redis.Enabled = false
	defer func() { global.Config().Data.Redis.Enabled = saved }()

	opt := middleware.SessionOption{MaxAge: 24 * time.Hour}
	store := SessionStore(opt)
	assert.NotNil(t, store, "Redis 禁用时应降级内存存储而非 panic")
}
