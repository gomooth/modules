package global

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gomooth/framework/redismanager"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
)

// TestAccessorsDisabledReturnError 全局组件禁用行为锚（docs/architecture.md
// 「全局组件访问」表）：Locker/Cache 未启用（实例未装配）时访问器返回明确
// error 而非 nil 实例——调用方未检查错误即用会 panic，这是 notes.md
// 「Cache 禁用但代码使用」陷阱的机制面。Redis 侧的禁用行为已收进连接
// 管理器（未注册即 Get 报 not found），锚移至 TestRedisManagerDisabled。
func TestAccessorsDisabledReturnError(t *testing.T) {
	savedLocker, savedCache := _locker, _cacheManager
	_locker, _cacheManager = nil, nil
	t.Cleanup(func() { _locker, _cacheManager = savedLocker, savedCache })

	l, err := Locker()
	assert.Nil(t, l)
	assert.Error(t, err, "锁禁用时 Locker 应返回明确错误")

	c, err := StringCacheManager()
	assert.Nil(t, c)
	assert.Error(t, err, "缓存禁用时 StringCacheManager 应返回明确错误")
}

// swapRedisManager 测试缝：换入空连接管理器并复位（包级管理器是进程内
// 单例，其他用例可能已注册连接，先隔离再断言）。
func swapRedisManager(t *testing.T) {
	t.Helper()
	savedManager, savedReleaseRegistered := _redisManager, _redisManagerReleaseRegistered
	_redisManager = redismanager.NewMemoryManager()
	t.Cleanup(func() {
		_redisManager, _redisManagerReleaseRegistered = savedManager, savedReleaseRegistered
	})
}

// swapConfig 测试缝：换入给定夹具解析出的配置并复位（config.Current 是
// 进程级单例；连接元素类型不导出，经 TOML 夹具构造）。
func swapConfig(t *testing.T, content string) {
	t.Helper()
	cfg, _, err := config.ParseConfig([]byte(content))
	require.NoError(t, err, "测试夹具应可解析")
	saved := config.Current()
	config.Swap(cfg)
	t.Cleanup(func() { config.Swap(saved) })
}

// swapDiscardLogger 测试缝：换入丢弃日志器（initRedis 装配路径走 Log.Debug，
// 单测进程未 InitLogger 时 Log 为 nil——直接换入省一次真实 logger 装配）。
func swapDiscardLogger(t *testing.T) {
	t.Helper()
	saved := Log
	Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	t.Cleanup(func() { Log = saved })
}

// TestRedisManagerDisabled Redis 访问经连接管理器后的禁用行为锚
// （docs/architecture.md「全局组件访问」表 Redis 行）：redis 未启用
// （四内置连接均未注册）时按名取用返回明确 error 而非 nil client——
// 调用方未检查错误即用会 panic，与旧访问器的 disabled 语义等价。
func TestRedisManagerDisabled(t *testing.T) {
	swapRedisManager(t)

	for _, name := range []string{RedisDefault, RedisSessionUser, RedisSessionAdmin, RedisCache} {
		client, err := Redis().Get(name)
		assert.Nil(t, client, "连接 %s 未注册时应返回 nil client", name)
		assert.Error(t, err, "连接 %s 未注册时应返回明确错误", name)
	}
}

// TestInitRedisRejectsDuplicateConnects 连接名冲突 fail-fast：connects 彼此
// 或与内置名（default/session:*）重名时 initRedis 启动报错——manager.Register
// 对重名是 last-write-wins（不报错），静默顶替会掩盖配置笔误。校验先于任何
// 连接构造（不触网即报），失败态不注册任何连接。
func TestInitRedisRejectsDuplicateConnects(t *testing.T) {
	cases := []struct {
		name    string
		content string
	}{
		{
			"connects 彼此重名",
			`
[data.redis]
enabled = true
addr    = "127.0.0.1:6379"

[[data.redis.connects]]
name = "a"
addr = "127.0.0.1:6379"

[[data.redis.connects]]
name = "a"
addr = "127.0.0.1:6379"
`,
		},
		{
			"connects 撞内置名",
			`
[data.redis]
enabled = true
addr    = "127.0.0.1:6379"

[[data.redis.connects]]
name = "default"
addr = "127.0.0.1:6379"
`,
		},
		{
			"connects 撞缓存存储名（cache 两栖注册会静默顶替）",
			`
[data.redis]
enabled = true
addr    = "127.0.0.1:6379"

[[data.redis.connects]]
name = "cache"
addr = "127.0.0.1:6379"
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			swapRedisManager(t)
			swapDiscardLogger(t)
			swapConfig(t, tc.content)

			err := initRedis()
			require.Error(t, err, "重名 connects 应启动报错")
			assert.Contains(t, err.Error(), "duplicated", "报错应点名 duplicated")
			assert.Empty(t, Redis().List(), "失败态不应注册任何连接")
		})
	}
}

// TestInitRedisDisabledSkipsConnects redis 关闭态全部连接不装配（含 connects）：
// enabled=false 时 initRedis 不触网、不注册——旧访问器「disabled 报错」
// 语义的管理器形态等价物。
func TestInitRedisDisabledSkipsConnects(t *testing.T) {
	swapRedisManager(t)
	swapDiscardLogger(t)
	swapConfig(t, `
[data.redis]
enabled = false

[[data.redis.connects]]
name = "a"
addr = "127.0.0.1:6379"
`)

	require.NoError(t, initRedis(), "关闭态 initRedis 应直接返回")
	assert.Empty(t, Redis().List(), "关闭态不应注册任何连接（含 connects）")
}

// TestInitRedisRegistersAndReleasesAll 装配正路径（miniredis 免真实设施）：
// 三只内置连接探活成功后注册进管理器；Release 经统一回收钩子 CloseAll——
// 关连接并清空注册表（此后 Get 报 not found，等价旧访问器的 disabled 语义）。
func TestInitRedisRegistersAndReleasesAll(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)

	mr := miniredis.RunT(t)
	swapRedisManager(t)
	swapDiscardLogger(t)
	swapConfig(t, `
[data.redis]
enabled = true
addr    = "`+mr.Addr()+`"
`)

	require.NoError(t, initRedis())
	assert.ElementsMatch(t, []string{RedisDefault, RedisSessionUser, RedisSessionAdmin}, Redis().List(),
		"三只内置连接应全部注册（Ping 成功后）")

	require.NoError(t, Release(context.Background()))
	assert.Empty(t, Redis().List(), "释放钩子应关连接并清空注册表（CloseAll）")
}

// TestInitCacheRegistersCacheConnect 缓存装配正路径（miniredis）：engine=redis
// 时缓存存储连接以 RedisCache 注册、缓存管理器可用——与 redis 主连接是否
// 启用无关（仅缓存启用形态独立成立）。缓存管理器是包级单例，用毕复位
// （泄漏会顶掉其他用例装配的真实例——count=2 第二迭代实证）。
func TestInitCacheRegistersCacheConnect(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)

	mr := miniredis.RunT(t)
	swapRedisManager(t)
	swapDiscardLogger(t)
	savedCacheManager := _cacheManager
	t.Cleanup(func() { _cacheManager = savedCacheManager })
	swapConfig(t, `
[data.cache]
enabled = true
engine  = "redis"

[data.cache.redis]
addr = "`+mr.Addr()+`"
`)

	require.NoError(t, initCache())
	assert.Contains(t, Redis().List(), RedisCache, "缓存存储连接应注册进管理器")
	_, err := StringCacheManager()
	require.NoError(t, err, "缓存管理器应可用")
}
