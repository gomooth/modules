package openapi

import (
	"context"
	"log/slog"
	"sync"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"server-api/internal/global"
)

// nonceTTL nonce 已见记录的存活时长：时间窗为 ±5min，同一 ts 的重放最晚
// 可活到 now = ts+5min，须覆盖全窗（2×窗 + 60s 余量）。
const nonceTTL = 11 * time.Minute

// nonceSeenSetMemCap 内存 seen-set 容量上限（懒清扫触发线）。
const nonceSeenSetMemCap = 10000

// nonceGuard nonce 查重器（开放面防重放）：Redis SETNX 或内存 seen-set。
type nonceGuard struct {
	client *goredis.Client

	mu      sync.Mutex
	seenMem map[string]time.Time // 内存降级态（键 appId:nonce）

	// nowFn 时钟注入（内存路径测试；缺省 time.Now）
	nowFn func() time.Time
}

// newNonceGuard 构造查重器（共享单例：auth 链每次 Guard() 调用本函数——
// Redis 形态键空间天然共享；内存降级形态查重集经单例跨链共享，同
// nonce 跨路由组重放可拒。探全局 Redis：启用 → Redis 查重（多实例精确）；
// 未启用 → 内存 seen-set。测试注入走 newNonceGuardWith（独立实例）。
var (
	nonceSharedMu    sync.Mutex
	nonceSharedGuard *nonceGuard
)

func newNonceGuard() *nonceGuard {
	nonceSharedMu.Lock()
	defer nonceSharedMu.Unlock()
	if nonceSharedGuard == nil {
		client, err := global.Redis().Get(global.RedisDefault)
		if err != nil {
			nonceSharedGuard = newNonceGuardWith(nil)
		} else {
			nonceSharedGuard = newNonceGuardWith(client)
		}
	}
	return nonceSharedGuard
}

// newNonceGuardWith 客户端注入缝（nil → 内存 seen-set；测试注入 miniredis）。
func newNonceGuardWith(client *goredis.Client) *nonceGuard {
	g := &nonceGuard{client: client, nowFn: time.Now}
	if client == nil {
		g.seenMem = make(map[string]time.Time)
	}
	return g
}

// seen 首见返回 true（占位成功），重复返回 false。
// Redis op 出错 fail-open（返回 true + Warn）：Redis 是可选组件，查重是
// 防重放软保护，不连坐开放面可用性；故障窗内重放保护归零由 docs 明示。
func (g *nonceGuard) seen(ctx context.Context, appID, nonce string) bool {
	key := "openapi:nonce:" + appID + ":" + nonce

	if g.client != nil {
		ok, err := g.client.SetNX(ctx, key, "1", nonceTTL).Result()
		if err != nil {
			slog.WarnContext(ctx, "openapi nonce guard store error, fail-open", "err", err)
			return true
		}
		return ok
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	now := g.nowFn()
	if len(g.seenMem) > nonceSeenSetMemCap {
		for k, exp := range g.seenMem {
			if now.After(exp) {
				delete(g.seenMem, k)
			}
		}
	}
	if exp, ok := g.seenMem[key]; ok && now.Before(exp) {
		return false
	}
	g.seenMem[key] = now.Add(nonceTTL)
	return true
}

// resetNonceGuardForTest 复位查重器共享单例（测试专用：内存态单例形态
// 的单测隔离缝，先例 mqhelper.UnregisterEngineForTest；生产禁用）。
func resetNonceGuardForTest() {
	nonceSharedMu.Lock()
	defer nonceSharedMu.Unlock()
	nonceSharedGuard = nil
}
