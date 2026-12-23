// Package cache 内部测试：OpenAPP 缓存全清（ClearWithAll）的 tag 键族扫删
// 接线——miniredis 直构 eko manager 与扫删闭包（形态参照 framework/dbcache
// 的 redis 测试基建），query 回调注入固定实体，不经 dao/DB。
package cache

import (
	"context"
	"io"
	"log/slog"
	"path"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	libcache "github.com/eko/gocache/lib/v4/cache"
	"github.com/eko/gocache/lib/v4/store"
	redisstore "github.com/eko/gocache/store/redis/v4"
	"github.com/gomooth/framework/dbcache"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/modules/account/internal/filter"
	"server-api/modules/account/internal/model"
)

// newMiniRedisCache miniredis 直构 eko 字符串缓存管理器与同实例客户端
// （缓存 store 与扫删闭包共享客户端，对应同库部署形态）。
func newMiniRedisCache(t *testing.T) (*libcache.Cache[string], *goredis.Client, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	mgr := libcache.New[string](redisstore.NewRedis(rdb, store.WithExpiration(5*time.Minute)))
	return mgr, rdb, mr
}

// keysMatching 返回 miniredis 中匹配 glob 模式的键（miniredis Keys 不支持
// 模式参数，path.Match 逐键匹配）。
func keysMatching(t *testing.T, mr *miniredis.Miniredis, pattern string) []string {
	t.Helper()
	var matched []string
	for _, k := range mr.Keys() {
		ok, err := path.Match(pattern, k)
		if err != nil {
			t.Fatalf("bad pattern %q: %v", pattern, err)
		}
		if ok {
			matched = append(matched, k)
		}
	}
	return matched
}

// TestOpenAPPClearAllSweepsOwnTagFamily 全清扫删接线端到端：First 写入
// 数据键与子 tag 集合键后 ClearWithAll，自有 tag 键族（精确键 + 冒号前缀
// 子 tag 键）与数据键全零；实例名互为前缀的兄弟实例与通用 tag 键不受波及。
func TestOpenAPPClearAllSweepsOwnTagFamily(t *testing.T) {
	mgr, rdb, mr := newMiniRedisCache(t)

	c := dbcache.New[model.OpenAPP, filter.OpenAPP]("openApp", mgr,
		dbcache.WithTagSweeper(newRedisTagSweeper(rdb)))
	// 兄弟实例名与 openApp 互为前缀：宽前缀扫删的连坐对象
	sibling := dbcache.New[model.OpenAPP, filter.OpenAPP]("openApp2", mgr)

	ctx := context.Background()
	_, err := c.First(ctx, 1, func(context.Context) (*model.OpenAPP, error) {
		return &model.OpenAPP{ID: 1, AppID: "app-key-1"}, nil
	})
	require.NoError(t, err)
	_, err = sibling.First(ctx, 2, func(context.Context) (*model.OpenAPP, error) {
		return &model.OpenAPP{ID: 2, AppID: "app-key-2"}, nil
	})
	require.NoError(t, err)

	// 前置：自有 tag 键族与数据键确实存在（防空转断言）
	require.NotEmpty(t, keysMatching(t, mr, "gocache_tag_dbcache:openApp:*"))
	require.True(t, mr.Exists("gocache_tag_dbcache:openApp"))
	require.NotEmpty(t, keysMatching(t, mr, "openApp:*"))

	require.NoError(t, c.Clear(ctx, dbcache.ClearWithAll(true)))

	// 自有 tag 键族清零（精确键 + 冒号前缀子 tag 键）
	assert.False(t, mr.Exists("gocache_tag_dbcache:openApp"))
	assert.Empty(t, keysMatching(t, mr, "gocache_tag_dbcache:openApp:*"))
	// 数据键零残留
	assert.Empty(t, keysMatching(t, mr, "openApp:*"))
	// 兄弟实例键族与通用 tag 键不受波及（宽前缀过匹配防护）
	assert.True(t, mr.Exists("gocache_tag_dbcache:openApp2"))
	assert.NotEmpty(t, keysMatching(t, mr, "openApp2:*"))
	assert.True(t, mr.Exists("gocache_tag_dbcache"))
}

// TestRedisTagSweeperDualModeNarrowing 扫删闭包契约直验：扫删键集合为
// 精确键 ∪ 冒号前缀键（双模式收窄）——自有键族连同成员数据键一并删除，
// 名互为前缀的兄弟实例键族与通用 tag 键不动。
func TestRedisTagSweeperDualModeNarrowing(t *testing.T) {
	_, rdb, mr := newMiniRedisCache(t)
	sweep := newRedisTagSweeper(rdb)

	// 自有键族：精确键与子 tag 键各挂成员数据键（SetAdd 的 cardinality 返回无断言价值，错误须查）
	_, err := mr.SetAdd("gocache_tag_dbcache:openApp", "openApp:first:1")
	require.NoError(t, err)
	_, err = mr.SetAdd("gocache_tag_dbcache:openApp:byAppID:app-1", "openApp:remember:byAppID:app-1")
	require.NoError(t, err)
	require.NoError(t, mr.Set("openApp:first:1", "seed"))
	require.NoError(t, mr.Set("openApp:remember:byAppID:app-1", "seed"))
	// 保护对象：兄弟实例（名互为前缀）与通用 tag 键
	_, err = mr.SetAdd("gocache_tag_dbcache:openApp2", "openApp2:first:2")
	require.NoError(t, err)
	require.NoError(t, mr.Set("openApp2:first:2", "seed"))
	_, err = mr.SetAdd("gocache_tag_dbcache", "openApp:first:1")
	require.NoError(t, err)

	require.NoError(t, sweep(context.Background(), "dbcache:openApp"))

	assert.False(t, mr.Exists("gocache_tag_dbcache:openApp"), "精确 tag 键应被扫删")
	assert.False(t, mr.Exists("gocache_tag_dbcache:openApp:byAppID:app-1"), "子 tag 键应被扫删")
	assert.False(t, mr.Exists("openApp:first:1"), "成员数据键应连带删除")
	assert.False(t, mr.Exists("openApp:remember:byAppID:app-1"), "成员数据键应连带删除")
	assert.True(t, mr.Exists("gocache_tag_dbcache:openApp2"), "兄弟实例 tag 键不得连带")
	assert.True(t, mr.Exists("openApp2:first:2"), "兄弟实例数据键不得连带")
	assert.True(t, mr.Exists("gocache_tag_dbcache"), "通用 tag 键不得点名连带")
}

// TestNewTagSweeperDegradesWhenRedisDisabled 生产构造降级路径：缓存存储
// Redis 未装配（CacheRedisClient 禁用态）时返回 nil（dbcache 侧按未注入
// 处理，全清仅失效自身 tag），不 panic。纯单测进程不初始化全局组件。
func TestNewTagSweeperDegradesWhenRedisDisabled(t *testing.T) {
	// 降级告警走 slog 默认 logger：测试内换丢弃 handler 防输出噪音
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	assert.Nil(t, newTagSweeper())
}

// TestOpenAPPCacherReusedPerManager 缓存实例记忆：同一命名空间与管理器复用
// 同一实例（含并发取用），换了缓存管理器或命名空间才各自重建。
func TestOpenAPPCacherReusedPerManager(t *testing.T) {
	resetOpenAppCacherForTest()
	t.Cleanup(resetOpenAppCacherForTest)
	// 实例构造走扫删降级分支（纯单测进程不装配缓存 Redis），告警走 slog
	// 默认 logger：测试内换丢弃 handler 防输出噪音
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	mgr, _, _ := newMiniRedisCache(t)
	first := cacherFor("openApp", mgr)
	assert.Same(t, first, cacherFor("openApp", mgr), "同一命名空间与管理器应复用同一实例")

	// 16 个协程各取一次 cacherFor("openApp", mgr) 存入 got[i]，Wait 后逐个：
	var wg sync.WaitGroup
	got := make([]dbcache.IDBCache[model.OpenAPP, filter.OpenAPP], 16)
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i] = cacherFor("openApp", mgr)
		}()
	}
	wg.Wait()
	for _, g := range got {
		assert.Same(t, first, g, "并发取用应拿到同一实例")
	}

	other, _, _ := newMiniRedisCache(t)
	assert.NotSame(t, first, cacherFor("openApp", other), "换了缓存管理器才重建")
	assert.NotSame(t, first, cacherFor("openApp2", mgr), "不同命名空间各自成实例")

	// 命名空间维度单独判别：上一步记忆槽里的管理器已不同，仅凭管理器判别
	// 也会重建；记忆槽换回原管理器后，同管理器取另一命名空间仍须重建
	warm := cacherFor("openApp", mgr)
	assert.NotSame(t, warm, cacherFor("openApp2", mgr), "同一管理器下不同命名空间应各自成实例")
}
