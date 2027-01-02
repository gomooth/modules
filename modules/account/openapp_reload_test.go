package account

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/account/internal/cache"
	"server-api/modules/account/internal/model"
)

// TestOpenAPPReloadCommandClearsCache 三方应用缓存失效命令（openapp:reload）：
// OpenAPP 缓存 TTL 1h 且无失效钩子——DB 手改三方应用（禁用/换钥）后最长
// 1h 仍验签放行；命令形态对齐 lang:reload 先例（DB 变更后手动清缓存即刻
// 生效）。断言走行为级：改库 → 缓存仍回旧值（命中）→ 跑命令 → 回新值
// （走库）。
func TestOpenAPPReloadCommandClearsCache(t *testing.T) {
	flushLoginRateLimitKeys(t)
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用（sqlite 开箱形态）——本用例需缓存")
	}
	// 模块 Register 登记命令（RegisterAll 幂等同效；注册态清理防泄漏）
	t.Cleanup(registry.ResetForTest)
	Module.Register()

	ctx := context.Background()
	require.NoError(t, migrate(ctx))
	db, _ := global.Database().Get("platform")

	appID := "openapp-reload-test"
	cleanup := func() {
		db.Unscoped().Where("app_id = ?", appID).Delete(&model.OpenAPP{})
	}
	cleanup()
	t.Cleanup(cleanup)
	// 缓存清理（首尾双清）：测试末态会缓存 state=0 条目（TTL 1h）、
	// 历史残留经 Redis 派生 db 槽回绕传播给后续撞槽进程（跨轮假红）——
	// 开测前清历史残留、收尾清自身残留
	require.NoError(t, cache.NewOpenAPP().ClearAll(ctx))
	t.Cleanup(func() { _ = cache.NewOpenAPP().ClearAll(ctx) })

	// 造行：启用态
	require.NoError(t, db.Create(&model.OpenAPP{
		AppID: appID, AppSecret: "sec-1", State: 1,
	}).Error)

	c := cache.NewOpenAPP()
	first, err := c.FirstByAppID(ctx, appID)
	require.NoError(t, err)
	assert.EqualValues(t, 1, first.State, "首次读取应见启用态")

	// 缓存 TTL 语义（风险位断言）：首读回源后键带 1h TTL（键名含命名空间
	// 与 byAppID 维度）
	client, err := global.Redis().Get(global.RedisCache)
	require.NoError(t, err)
	ttl, err := client.TTL(ctx, "openApp:remember:byAppID:"+appID).Result()
	require.NoError(t, err)
	assert.Greater(t, ttl, 50*time.Minute, "缓存条目应带约 1h TTL")
	assert.Less(t, ttl, time.Hour+time.Minute, "TTL 上界不超时窗")

	// DB 改禁用——缓存窗口内仍读旧值（证明缓存真在生效）
	require.NoError(t, db.Model(&model.OpenAPP{}).Where("app_id = ?", appID).
		Update("state", 0).Error)
	stale, err := c.FirstByAppID(ctx, appID)
	require.NoError(t, err)
	assert.EqualValues(t, 1, stale.State, "缓存 TTL 窗口内应回旧值（命中）")

	// 命令登记在位（Register 期经 registry）
	cmd, ok := registry.CommandByName("openapp:reload")
	require.True(t, ok, "openapp:reload 命令应经模块 Register 登记")
	require.NoError(t, cmd.Run(ctx, nil))

	// 清缓存后走库：禁用态生效
	fresh, err := c.FirstByAppID(ctx, appID)
	require.NoError(t, err)
	assert.EqualValues(t, 0, fresh.State, "reload 后应走库回新值（禁用即刻生效）")
}
