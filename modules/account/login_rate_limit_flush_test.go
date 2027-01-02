package account

import (
	"context"
	"testing"

	"server-api/internal/global"
)

// flushLoginRateLimitKeys 清理登录限流 Redis 键（login:limiter:*）。
// 登录限流启用 Redis store 后计数为进程级共享（真实 Redis 派生 db）：挂登录
// 路由的用例若不自清，同包先行用例的登录请求会耗尽 IP/账号预算，后续用例
// 第一步即 429（跨用例污染；内存 store 时代每次挂载即新计数器，无此问题）。
// best-effort：Redis 未启用（sqlite 开箱形态）时跳过。
func flushLoginRateLimitKeys(t *testing.T) {
	t.Helper()

	client, err := global.Redis().Get(global.RedisDefault)
	if err != nil {
		return
	}

	ctx := context.Background()
	keys, err := client.Keys(ctx, "login:limiter:*").Result()
	if err != nil || len(keys) == 0 {
		return
	}
	_ = client.Del(ctx, keys...).Err()
}
