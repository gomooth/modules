package helper

import (
	"context"
	"testing"
	"time"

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

// TestStatefulStoresRedisDisabled stateful 会话链的 Redis 依赖锚：四个
// store helper 在会话客户端未装配（Redis 未启用）时返回明确错误
// ErrSessionRedisDisabled（错误码 11011 + 启用指引），fail-secure 无内存
// 降级——「未启用时降级内存存储」的旧口径已随无调用的降级工厂退役。
func TestStatefulStoresRedisDisabled(t *testing.T) {
	savedUser, savedAdmin := global.SessionStoreClient, global.AdminSessionStoreClient
	global.SessionStoreClient, global.AdminSessionStoreClient = nil, nil
	t.Cleanup(func() {
		global.SessionStoreClient, global.AdminSessionStoreClient = savedUser, savedAdmin
	})

	_, err := AdminStatefulStore()
	assert.ErrorIs(t, err, ErrSessionRedisDisabled)
	_, err = UserStatefulStore()
	assert.ErrorIs(t, err, ErrSessionRedisDisabled)
	_, err = RefreshAdminStatefulStore()
	assert.ErrorIs(t, err, ErrSessionRedisDisabled)
	_, err = RefreshUserStatefulStore()
	assert.ErrorIs(t, err, ErrSessionRedisDisabled)
}

// TestErrSessionRedisDisabledCode 会话依赖码值锚：account 段 11011——
// 四位数段（<10000）已归还中立库，模块域活码不得残留旧段。
func TestErrSessionRedisDisabledCode(t *testing.T) {
	xe, ok := ErrSessionRedisDisabled.(interface{ ErrorCode() int })
	if !ok {
		t.Fatalf("ErrSessionRedisDisabled 应携带错误码（xerror 形态），实际 %T", ErrSessionRedisDisabled)
	}
	if got := xe.ErrorCode(); got != 11011 {
		t.Errorf("ErrSessionRedisDisabled 码 = %d, want 11011", got)
	}
}
