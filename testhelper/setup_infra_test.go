package testhelper

// 基础设施程序化置位验证：SetupTestWithOptions 在配置载入后、数据库初始化
// 前，把启用档位（SetupOptions 选项）、Redis 地址与 PostgreSQL 连接（环境
// 变量）、缺省凭证加密密钥写进内存态配置——测试进程不再依赖入库配置文件
// 预先写好这些差异。

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/internal/secrets"
)

// infraFixtureAddr 夹具里六处 Redis 地址的原值（改写用例与保持用例共同对照）。
const infraFixtureAddr = "127.0.0.1:6379"

// infraFixtureDSN PostgreSQL 档用例的 PG_TEST_DSN 取值。
const infraFixtureDSN = "host=127.0.0.1 port=5432 user=postgres dbname=server_api_test sslmode=disable"

// writeInfraConfigFixture 写一份最小配置夹具并返回配置文件路径：sqlite 的
// platform 连接、日志目录、六处 Redis 地址（三处启用开关全关；含一条具名
// 连接 `orders`，db 预置非派生值 1 供隔离派生断言）、凭证加密密钥留空。
// connectName 可换成非 platform 名（验证缺连接的报错路径）。
func writeInfraConfigFixture(t *testing.T, connectName string) string {
	return writeInfraConfigFixtureWithSecret(t, connectName, "")
}

// writeInfraConfigFixtureWithSecret 同 writeInfraConfigFixture，[app].secret
// 取给定值（空串等价未配置，非空用于验证「已配置不补位」）。
func writeInfraConfigFixtureWithSecret(t *testing.T, connectName, appSecret string) string {
	t.Helper()
	tmp := t.TempDir()
	content := fmt.Sprintf(`[app]
encryption_key = ""
secret = %q

[app.log]
dir = "storage/logs"

[[data.persistent.connects]]
name = %q
type = "sqlite"
dsn = %q

[data.redis]
enabled = false
addr = %q

[[data.redis.connects]]
name = "orders"
addr = %q
db = 1

[data.cache]
enabled = false

[data.cache.redis]
enabled = false
addr = %q

[data.locker]
enabled = false

[data.locker.redis]
enabled = false
addr = %q

[consumer.redis]
enabled = false
addr = %q

[producer.redis]
enabled = false
addr = %q
`, appSecret, connectName, filepath.Join(tmp, "x.db"),
		infraFixtureAddr, infraFixtureAddr, infraFixtureAddr, infraFixtureAddr, infraFixtureAddr, infraFixtureAddr)
	path := filepath.Join(tmp, "config.toml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	return path
}

// infraSetupOptions 以夹具配置路径构造轻档 setup 选项（Env/LogLevel 取缺省）。
func infraSetupOptions(cfgPath string) SetupOptions {
	opts := DefaultSetupOptions()
	opts.ConfigPath = cfgPath
	return opts
}

// TestSetupInfraOverridesEnableTriad 启用档位随 SetupOptions 选项置位：
// 三开选项在配置载入后写进内存态配置（WithDB=false，不触发任何真实连接）。
func TestSetupInfraOverridesEnableTriad(t *testing.T) {
	if testing.Short() {
		t.Skip("三开选项在 -short 单测档被 setup 短路，本用例仅在完整档验证")
	}
	cfgPath := writeInfraConfigFixture(t, "platform")
	t.Cleanup(global.ResetForTest)

	opts := infraSetupOptions(cfgPath)
	opts.WithRedis = true
	opts.WithCache = true
	opts.WithLocker = true
	require.NoError(t, SetupTestWithOptions(opts))

	cfg := global.Config()
	assert.True(t, cfg.Data.Redis.Enabled, "WithRedis 应置位 [data.redis].enabled")
	assert.True(t, cfg.Data.Cache.Enabled, "WithCache 应置位 [data.cache].enabled")
	assert.True(t, cfg.Data.Locker.Enabled, "WithLocker 应置位 [data.locker].enabled")
}

// TestSetupInfraOverridesRedisAddrFromEnv TEST_REDIS_ADDR 去空白后非空即
// 写入六处 Redis 地址（主连接/具名连接/缓存/锁/消费者/生产者）。
func TestSetupInfraOverridesRedisAddrFromEnv(t *testing.T) {
	if testing.Short() {
		t.Skip("地址改写在 -short 单测档不执行，本用例仅在完整档验证")
	}
	cfgPath := writeInfraConfigFixture(t, "platform")
	t.Cleanup(global.ResetForTest)
	t.Setenv("TEST_REDIS_ADDR", " redis:6379 ")

	require.NoError(t, SetupTestWithOptions(infraSetupOptions(cfgPath)))

	cfg := global.Config()
	assert.Equal(t, "redis:6379", cfg.Data.Redis.Addr, "主连接地址应取 TEST_REDIS_ADDR")
	require.NotEmpty(t, cfg.Data.Redis.Connects, "夹具应含一条具名连接供断言")
	assert.Equal(t, "redis:6379", cfg.Data.Redis.Connects[0].Addr, "具名连接地址应取 TEST_REDIS_ADDR")
	assert.Equal(t, "redis:6379", cfg.Data.Cache.Redis.Addr, "缓存地址应取 TEST_REDIS_ADDR")
	assert.Equal(t, "redis:6379", cfg.Data.Locker.Redis.Addr, "锁地址应取 TEST_REDIS_ADDR")
	assert.Equal(t, "redis:6379", cfg.Consumer.Redis.Addr, "消费者地址应取 TEST_REDIS_ADDR")
	assert.Equal(t, "redis:6379", cfg.Producer.Redis.Addr, "生产者地址应取 TEST_REDIS_ADDR")
}

// TestSetupInfraOverridesPostgresFromEnv PG_TEST_DSN 把 platform 连接切换为
// PostgreSQL：Driver 改写、Dsn 原样落位。
func TestSetupInfraOverridesPostgresFromEnv(t *testing.T) {
	if testing.Short() {
		t.Skip("连接切换在 -short 单测档不执行，本用例仅在完整档验证")
	}
	cfgPath := writeInfraConfigFixture(t, "platform")
	t.Cleanup(global.ResetForTest)
	t.Setenv("PG_TEST_DSN", infraFixtureDSN)

	require.NoError(t, SetupTestWithOptions(infraSetupOptions(cfgPath)))

	conn := global.Config().Data.Persistent.Connects[0]
	require.Equal(t, "platform", conn.Name, "夹具首个连接应为 platform")
	assert.Equal(t, "postgres", conn.Driver, "platform 连接应切换为 PostgreSQL")
	assert.Equal(t, infraFixtureDSN, conn.Dsn, "platform 连接串应取 PG_TEST_DSN")
}

// TestSetupInfraOverridesPostgresRequiresPlatformConnect PG_TEST_DSN 已设而
// 配置缺 platform 连接时报错（PostgreSQL 档无法切换，不得静默忽略）。
func TestSetupInfraOverridesPostgresRequiresPlatformConnect(t *testing.T) {
	if testing.Short() {
		t.Skip("连接切换在 -short 单测档不执行，本用例仅在完整档验证")
	}
	cfgPath := writeInfraConfigFixture(t, "other")
	t.Cleanup(global.ResetForTest)
	t.Setenv("PG_TEST_DSN", infraFixtureDSN)

	err := SetupTestWithOptions(infraSetupOptions(cfgPath))
	require.Error(t, err)
	assert.ErrorContains(t, err, "platform")
}

// TestSetupInfraOverridesInjectsTestEncryptionKey 配置未给凭证加密密钥时
// 注入测试缺省密钥：写回配置，secrets 按「已配置」启动。
func TestSetupInfraOverridesInjectsTestEncryptionKey(t *testing.T) {
	cfgPath := writeInfraConfigFixture(t, "platform")
	t.Cleanup(global.ResetForTest)

	require.NoError(t, SetupTestWithOptions(infraSetupOptions(cfgPath)))

	assert.Equal(t, testEncryptionKey, global.Config().App.EncryptionKey, "配置未给密钥时应把测试缺省密钥写回配置")
	assert.True(t, secrets.Configured(), "密钥注入后 secrets 应处于已配置态")
}

// TestSetupInfraOverridesInjectsTestJWTSecret 配置未给 JWT 密钥时注入测试
// 缺省值：登录签发链在零配置形态（锚定样例配置、密钥键为变量引用且无环境
// 来源时展开为空）开箱可用；已配置则保持原值。
func TestSetupInfraOverridesInjectsTestJWTSecret(t *testing.T) {
	cfgPath := writeInfraConfigFixture(t, "platform")
	t.Cleanup(global.ResetForTest)

	require.NoError(t, SetupTestWithOptions(infraSetupOptions(cfgPath)))
	assert.Equal(t, testJWTSecret, global.Config().App.Secret, "配置未给密钥时应把测试缺省密钥写回配置")

	customPath := writeInfraConfigFixtureWithSecret(t, "platform", "from-config")
	require.NoError(t, SetupTestWithOptions(infraSetupOptions(customPath)))
	assert.Equal(t, "from-config", global.Config().App.Secret, "已配置密钥不得被缺省值覆盖")
}

// TestSetupInfraOverridesRedisAddrTrimmed TEST_REDIS_ADDR 去空白后为空视为
// 未设置：六处地址保持夹具原值。
func TestSetupInfraOverridesRedisAddrTrimmed(t *testing.T) {
	if testing.Short() {
		t.Skip("地址改写在 -short 单测档不执行，本用例仅在完整档验证")
	}
	cfgPath := writeInfraConfigFixture(t, "platform")
	t.Cleanup(global.ResetForTest)
	t.Setenv("TEST_REDIS_ADDR", "   ")

	require.NoError(t, SetupTestWithOptions(infraSetupOptions(cfgPath)))

	cfg := global.Config()
	assert.Equal(t, infraFixtureAddr, cfg.Data.Redis.Addr, "空白 TEST_REDIS_ADDR 不得改写主连接地址")
	require.NotEmpty(t, cfg.Data.Redis.Connects, "夹具应含一条具名连接供断言")
	assert.Equal(t, infraFixtureAddr, cfg.Data.Redis.Connects[0].Addr, "空白 TEST_REDIS_ADDR 不得改写具名连接地址")
	assert.Equal(t, infraFixtureAddr, cfg.Data.Cache.Redis.Addr, "空白 TEST_REDIS_ADDR 不得改写缓存地址")
	assert.Equal(t, infraFixtureAddr, cfg.Data.Locker.Redis.Addr, "空白 TEST_REDIS_ADDR 不得改写锁地址")
	assert.Equal(t, infraFixtureAddr, cfg.Consumer.Redis.Addr, "空白 TEST_REDIS_ADDR 不得改写消费者地址")
	assert.Equal(t, infraFixtureAddr, cfg.Producer.Redis.Addr, "空白 TEST_REDIS_ADDR 不得改写生产者地址")
}

// TestSetupInfraOverridesIdempotent 同进程连续两次 setup（同参数）幂等：
// 置位重复执行不产生错误，且六处 Redis 地址、三处启用位与注入的两组密钥
// 逐项与第一次后一致。
func TestSetupInfraOverridesIdempotent(t *testing.T) {
	if testing.Short() {
		t.Skip("置位在 -short 单测档不执行，本用例仅在完整档验证")
	}
	cfgPath := writeInfraConfigFixture(t, "platform")
	t.Cleanup(global.ResetForTest)
	t.Setenv("TEST_REDIS_ADDR", "redis:6379")

	opts := infraSetupOptions(cfgPath)
	require.NoError(t, SetupTestWithOptions(opts))
	cfg := global.Config()
	firstAddrs := []string{
		cfg.Data.Redis.Addr,
		cfg.Data.Redis.Connects[0].Addr,
		cfg.Data.Cache.Redis.Addr,
		cfg.Data.Locker.Redis.Addr,
		cfg.Consumer.Redis.Addr,
		cfg.Producer.Redis.Addr,
	}
	firstEnabled := []bool{cfg.Data.Redis.Enabled, cfg.Data.Cache.Enabled, cfg.Data.Locker.Enabled}
	firstSecret := cfg.App.Secret
	firstEncryptionKey := cfg.App.EncryptionKey

	require.NoError(t, SetupTestWithOptions(opts), "同参数二次 setup 应幂等无错误")
	cfg = global.Config()
	assert.Equal(t, firstAddrs, []string{
		cfg.Data.Redis.Addr,
		cfg.Data.Redis.Connects[0].Addr,
		cfg.Data.Cache.Redis.Addr,
		cfg.Data.Locker.Redis.Addr,
		cfg.Consumer.Redis.Addr,
		cfg.Producer.Redis.Addr,
	}, "二次 setup 后六处 Redis 地址应与第一次后一致")
	assert.Equal(t, firstEnabled, []bool{cfg.Data.Redis.Enabled, cfg.Data.Cache.Enabled, cfg.Data.Locker.Enabled},
		"二次 setup 后三处启用位应与第一次后一致")
	assert.Equal(t, firstSecret, cfg.App.Secret, "二次 setup 后 JWT 密钥应与第一次后一致")
	assert.Equal(t, firstEncryptionKey, cfg.App.EncryptionKey, "二次 setup 后凭证加密密钥应与第一次后一致")
}

// TestSetupShortSkipsInfraOverrides -short 档下请求重档设施的 setup 在配置
// 载入之前短路返回既有错误；轻档 setup 照常执行，但基础设施置位（含环境
// 变量改写）同样不得发生。
func TestSetupShortSkipsInfraOverrides(t *testing.T) {
	shortFlag := flag.Lookup("test.short")
	require.NotNil(t, shortFlag, "testing 包应已注册 test.short 旗标")
	original := shortFlag.Value.String()
	require.NoError(t, flag.Set("test.short", "true"))
	t.Cleanup(func() { _ = flag.Set("test.short", original) })

	cfgPath := writeInfraConfigFixtureWithSecret(t, "platform", "from-config")
	t.Cleanup(global.ResetForTest)
	// 先以轻档选项完成一次 setup 固定断言基线：短路发生在配置载入之前，
	// 失败路径不触碰配置——基线即夹具原值
	require.NoError(t, SetupTestWithOptions(infraSetupOptions(cfgPath)))
	t.Setenv("TEST_REDIS_ADDR", "redis:6379")

	opts := infraSetupOptions(cfgPath)
	opts.WithDB = true
	err := SetupTestWithOptions(opts)
	require.ErrorContains(t, err, "heavy tier skipped in short mode")

	cfg := global.Config()
	assert.Equal(t, infraFixtureAddr, cfg.Data.Redis.Addr, "短路后 Redis 地址不得被环境变量改写")
	assert.False(t, cfg.Data.Redis.Enabled, "短路后启用档位不得被置位")

	// -short 下的轻档 setup（重档设施选项全关）不短路：地址、启用位与已配置
	// 密钥都保持夹具值，环境变量改写不得发生
	require.NoError(t, SetupTestWithOptions(infraSetupOptions(cfgPath)))
	cfg = global.Config()
	assert.Equal(t, infraFixtureAddr, cfg.Data.Redis.Addr, "-short 轻档 setup 不得改写主连接地址")
	assert.Equal(t, infraFixtureAddr, cfg.Data.Cache.Redis.Addr, "-short 轻档 setup 不得改写缓存地址")
	assert.Equal(t, infraFixtureAddr, cfg.Data.Locker.Redis.Addr, "-short 轻档 setup 不得改写锁地址")
	assert.Equal(t, infraFixtureAddr, cfg.Consumer.Redis.Addr, "-short 轻档 setup 不得改写消费者地址")
	assert.Equal(t, infraFixtureAddr, cfg.Producer.Redis.Addr, "-short 轻档 setup 不得改写生产者地址")
	assert.False(t, cfg.Data.Redis.Enabled, "-short 轻档 setup 不得置位 Redis")
	assert.False(t, cfg.Data.Cache.Enabled, "-short 轻档 setup 不得置位缓存")
	assert.False(t, cfg.Data.Locker.Enabled, "-short 轻档 setup 不得置位锁")
	assert.Equal(t, "from-config", cfg.App.Secret, "-short 轻档 setup 不得改写已配置密钥")
}
