// Package lang 内部测试：词条缓存清空「先行发现 + 全点名」的纯函数切面
// ——discoverLanguages（轻量预扫不写缓存）与 invalidateLangCache（清空
// 点名语言全集）。miniredis 直构 eko 缓存管理器（不经 global，形态参照
// account open_app 缓存测试的同款基建）；文件侧发现源经伪项目根 +
// t.Chdir 注入（自带并行禁用语义）。
package lang

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	libcache "github.com/eko/gocache/lib/v4/cache"
	"github.com/eko/gocache/lib/v4/store"
	redisstore "github.com/eko/gocache/store/redis/v4"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
)

// newMiniRedisCache miniredis 直构 eko 字符串缓存管理器与实例句柄
// （不经 global：直测 invalidateLangCache 的 tag 点名删除行为）。
func newMiniRedisCache(t *testing.T) (*libcache.Cache[string], *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	mgr := libcache.New[string](redisstore.NewRedis(rdb, store.WithExpiration(5*time.Minute)))
	return mgr, mr
}

// disablePersistentForTest 显式关闭 DB 侧门控（重档先跑的用例可能已加载
// 真实配置启用 Persistent——文件侧切面测试不得触库），t.Cleanup 复位
// （全局态清理纪律）。
func disablePersistentForTest(t *testing.T) {
	t.Helper()
	saved := config.Current().Data.Persistent
	config.Current().Data.Persistent.Enabled = false
	t.Cleanup(func() { config.Current().Data.Persistent = saved })
}

// TestInvalidateLangCacheClearsPerLanguageKeys 清空点名集合必须覆盖
// per-language tag 键：写入侧每键挂双 tag（["lang", "<language>"]）——只点
// "lang" 会留下 gocache_tag_<language> 集合键 30 天残留（成员引用悬空）。
// 全点名后通用 tag、点名语言 tag 与成员数据键全删；点名未预种语言（键不
// 存在）静默无操作；退役语言（发现集外，点名不到）tag 键不动——孤儿键
// 无人续期 TTL 自然死（键卫生设计语义，不扫删）。
func TestInvalidateLangCacheClearsPerLanguageKeys(t *testing.T) {
	mgr, mr := newMiniRedisCache(t)
	ctx := context.Background()

	// 当前写入形态预种：数据键挂双 tag
	require.NoError(t, mgr.Set(ctx, "lang:zh-CN:10001", "词条一",
		store.WithTags([]string{"lang", "zh-CN"}),
		store.WithExpiration(30*24*time.Hour)))
	// 退役语言历史写入形态预种（Redis 有、发现集无）
	require.NoError(t, mgr.Set(ctx, "lang:fr-FR:10001", "retired",
		store.WithTags([]string{"lang", "fr-FR"}),
		store.WithExpiration(30*24*time.Hour)))

	// 前置：tag 集合键确实存在（防空转断言）
	require.True(t, mr.Exists("gocache_tag_lang"), "前置：通用 tag 键存在")
	require.True(t, mr.Exists("gocache_tag_zh-CN"), "前置：语言 tag 键存在")
	require.True(t, mr.Exists("gocache_tag_fr-FR"), "前置：退役语言 tag 键存在")

	// en-US 未预种：点名不存在的语言应静默无操作不报错
	require.NoError(t, invalidateLangCache(ctx, mgr, []string{"zh-CN", "en-US"}))

	assert.False(t, mr.Exists("gocache_tag_lang"), "通用 tag 键应删")
	assert.False(t, mr.Exists("gocache_tag_zh-CN"), "点名语言 tag 键应删")
	assert.False(t, mr.Exists("lang:zh-CN:10001"), "成员数据键应随点名删除")
	assert.False(t, mr.Exists("lang:fr-FR:10001"),
		"退役语言数据键是通用 tag 成员，应随通用点名删除")
	assert.True(t, mr.Exists("gocache_tag_fr-FR"),
		"退役语言 tag 键点不到名，不得连带扫删（TTL 自然死）")
}

// TestDiscoverLanguagesSkipsBadFilenames 坏文件名容错：langs 目录混入
// 非语言标识文件名（notalang.json）时跳过不报错（与 initForLocal 同款
// continue 语义）；DB 侧门控关闭，纯文件切面（两源：通用目录+模块 langs）。
func TestDiscoverLanguagesSkipsBadFilenames(t *testing.T) {
	disablePersistentForTest(t)

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "shared", "lang", "langs"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "shared", "lang", "langs", "zh-CN.json"), []byte(`{}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "shared", "lang", "langs", "notalang.json"), []byte(`{}`), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "modules", "m1", "langs"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "modules", "m1", "langs", "en-US.json"), []byte(`{}`), 0o644))
	t.Chdir(root)

	langs, err := discoverLanguages(context.Background())
	require.NoError(t, err, "坏文件名应跳过不报错")
	assert.ElementsMatch(t, []string{"zh-CN", "en-US"}, langs,
		"坏文件名跳过，两源正常语言全发现")
}

// TestDiscoverLanguagesDbDisabled DB 侧禁用降级：Persistent.Enabled=false
// 时跳过 DB 查询不报错，返回文件侧发现集（与 initForMysql 门控同款）。
func TestDiscoverLanguagesDbDisabled(t *testing.T) {
	disablePersistentForTest(t)

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "shared", "lang", "langs"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "shared", "lang", "langs", "zh-CN.json"), []byte(`{}`), 0o644))
	t.Chdir(root)

	langs, err := discoverLanguages(context.Background())
	require.NoError(t, err, "DB 禁用应降级不报错")
	assert.Equal(t, []string{"zh-CN"}, langs, "DB 侧空时返回文件集")
}
