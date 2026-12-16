package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// clearOverrideEnv 封闭环境：把进程环境里已有的全部覆盖前缀变量置空（空值 =
// 未设置）。开发机 shell 或 compose 导出的变量不得渗入用例——断言只反映用例
// 自己的 t.Setenv，故须在每个覆盖用例的首行调用（先于用例内的 t.Setenv；子用例
// 继承父用例的环境）。按 os.Environ() 前缀匹配而非维护变量清单：日后新增的
// 覆盖变量自动纳入封闭。前缀选择变量（QST_ENV_PREFIX）一并复位为空（缺省 QST）；
// 用自定义前缀的用例把前缀作为变长参数传入一并封闭。
func clearOverrideEnv(t *testing.T, prefixes ...string) {
	t.Helper()
	t.Setenv("QST_ENV_PREFIX", "")
	names := []string{"QST_"}
	for _, p := range prefixes {
		if p != "" {
			names = append(names, p+"_")
		}
	}
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		for _, prefix := range names {
			if strings.HasPrefix(name, prefix) {
				t.Setenv(name, "")
			}
		}
	}
}

// redisConfigs 返回五处受 <P>_REDIS_* 同时作用的 redis 段
// （[data.redis]、[data.locker.redis]、[data.cache.redis]、[consumer.redis]、
// [producer.redis]）。指针形态：用例逐一预置配置值（证明是「覆盖」而非零值
// 巧合）并逐一断言。
func redisConfigs(cfg *ProjectConfig) []*redisConfig {
	return []*redisConfig{
		&cfg.Data.Redis,
		&cfg.Data.Locker.Redis,
		&cfg.Data.Cache.Redis,
		&cfg.Consumer.Redis,
		&cfg.Producer.Redis,
	}
}

// TestApplyEnvOverridesDSNAndRedis DSN 覆盖按名落在 platform 连接上（不是
// 首个连接——非 platform 连接排在前面时不得被误写），Redis 地址同时作用于
// 五处 redis 段。
func TestApplyEnvOverridesDSNAndRedis(t *testing.T) {
	clearOverrideEnv(t) // 封闭环境：先于本用例的 t.Setenv
	const dsn = "host=db user=postgres dbname=platform port=5432 sslmode=disable"
	t.Setenv("QST_DB_DSN", dsn)
	t.Setenv("QST_REDIS_ADDR", "redis:6379")

	cfg := &ProjectConfig{}
	cfg.Data.Persistent.Connects = []dBConnectConfig{
		{Name: "analytics", Driver: "mysql", Dsn: "analytics-from-toml"},
		{Name: "platform", Driver: "postgres", Dsn: "platform-from-toml"},
	}
	for _, r := range redisConfigs(cfg) {
		r.Addr = "127.0.0.1:6379"
	}

	require.NoError(t, ApplyEnvOverrides(cfg))

	assert.Equal(t, dsn, cfg.Data.Persistent.Connects[1].Dsn, "platform 连接的 DSN 应为环境值")
	assert.Equal(t, "analytics-from-toml", cfg.Data.Persistent.Connects[0].Dsn, "非 platform 连接不受影响")
	for i, r := range redisConfigs(cfg) {
		assert.Equal(t, "redis:6379", r.Addr, "redis 段[%d] 的地址应为环境值", i)
	}
}

// TestApplyEnvOverridesAppendsMissingConnect 配置里没有 platform 连接时，设了
// DSN 即按内置默认值在末尾追加一条（driver 未设置取 mysql——模板缺省方言）；
// 既有连接保持。
func TestApplyEnvOverridesAppendsMissingConnect(t *testing.T) {
	clearOverrideEnv(t) // 封闭环境：先于本用例的 t.Setenv
	t.Setenv("QST_DB_DSN", "platform-dsn")

	cfg := &ProjectConfig{}
	cfg.Data.Persistent.Connects = []dBConnectConfig{
		{Name: "analytics", Driver: "mysql", Dsn: "analytics-from-toml"},
	}

	require.NoError(t, ApplyEnvOverrides(cfg))

	want := dBConnectConfig{
		Name:        "platform",
		Dsn:         "platform-dsn",
		Driver:      "mysql",
		MaxIdle:     10,
		MaxOpen:     100,
		MaxLifeTime: 3600,
	}
	require.Len(t, cfg.Data.Persistent.Connects, 2, "应追加恰好一条 platform 连接")
	assert.Equal(t, want, cfg.Data.Persistent.Connects[1], "platform 连接应按内置默认值追加在末尾")
	assert.Equal(t, "analytics-from-toml", cfg.Data.Persistent.Connects[0].Dsn, "既有连接不受影响")
}

// TestResolveSecretFileMissing 引用的文件不存在：报错信息含该路径（启动即报，
// 不得静默成空串）。
func TestResolveSecretFileMissing(t *testing.T) {
	_, err := resolveSecret("file:/nonexistent")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "/nonexistent")
}

// TestResolveSecretReadsTrimmed file: 引用取文件内容并去掉首尾空白。
func TestResolveSecretReadsTrimmed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret")
	require.NoError(t, os.WriteFile(path, []byte("  s3cret\n"), 0o600))

	got, err := resolveSecret("file:" + path)

	require.NoError(t, err)
	assert.Equal(t, "s3cret", got)
}

// TestParseConfigAppliesEnv ParseConfig 接入覆盖：TOML 已有 DSN，环境变量非空
// 即以环境值为准（环境变量 > 配置文件）。
func TestParseConfigAppliesEnv(t *testing.T) {
	clearOverrideEnv(t) // 封闭环境：先于本用例的 t.Setenv
	raw := `
[data.persistent]
enabled = true

[[data.persistent.connects]]
name = "platform"
type = "sqlite"
dsn = "file-from-toml.db"
`
	t.Setenv("QST_DB_DSN", "env-override.db")

	cfg, _, err := ParseConfig([]byte(raw))

	require.NoError(t, err)
	require.Len(t, cfg.Data.Persistent.Connects, 1)
	assert.Equal(t, "env-override.db", cfg.Data.Persistent.Connects[0].Dsn)
}

// TestParseConfigAppliesEnvBeforeValidate 覆盖先于 validate：经环境变量把环境
// 切成 prod 后，出厂默认 secret 的弱凭据闸必须照样拦截——顺序颠倒则经环境
// 注入的 prod 绕过闸。
func TestParseConfigAppliesEnvBeforeValidate(t *testing.T) {
	clearOverrideEnv(t) // 封闭环境：先于本用例的 t.Setenv
	raw := `
[app]
env = "local"
secret = "go-quick-server-template"
`
	_, _, err := ParseConfig([]byte(raw))
	require.NoError(t, err, "对照：不设环境变量时 local 携带默认 secret 放行")

	t.Setenv("QST_APP_ENV", "prod")
	_, _, err = ParseConfig([]byte(raw))

	require.Error(t, err, "经环境变量切到 prod 后默认 secret 应被拦截")
	assert.Contains(t, err.Error(), "secret")
}

// TestApplyEnvOverridesAppFields [app] 段启动必需项的映射。
func TestApplyEnvOverridesAppFields(t *testing.T) {
	clearOverrideEnv(t) // 封闭环境：先于本用例的 t.Setenv
	t.Setenv("QST_APP_ENV", "prod")
	t.Setenv("QST_SECRET", "env-secret")
	t.Setenv("QST_ADMIN_ACCOUNT", "env-account")
	t.Setenv("QST_ADMIN_PASSWORD", "env-password")
	t.Setenv("QST_IDGEN_WORKER_ID", "2")

	cfg := &ProjectConfig{}
	cfg.App.Env = "local"
	cfg.App.Secret = "toml-secret"
	cfg.App.Admin.Account = "toml-account"
	cfg.App.Admin.Password = "toml-password"
	cfg.App.IDGenWorkerID = 7

	require.NoError(t, ApplyEnvOverrides(cfg))

	assert.Equal(t, "prod", cfg.App.Env)
	assert.Equal(t, "env-secret", cfg.App.Secret)
	assert.Equal(t, "env-account", cfg.App.Admin.Account)
	assert.Equal(t, "env-password", cfg.App.Admin.Password)
	assert.Equal(t, int64(2), cfg.App.IDGenWorkerID)
}

// TestApplyEnvOverridesEncryptionKey 凭证加密密钥的映射：QST_ENCRYPTION_KEY
// 覆盖 [app].encryption_key。
func TestApplyEnvOverridesEncryptionKey(t *testing.T) {
	clearOverrideEnv(t) // 封闭环境：先于本用例的 t.Setenv
	t.Setenv("QST_ENCRYPTION_KEY", "key-from-env")
	cfg := &ProjectConfig{}
	require.NoError(t, ApplyEnvOverrides(cfg))
	assert.Equal(t, "key-from-env", cfg.App.EncryptionKey)
}

// TestApplyEnvOverridesEmptyDoesNotOverride 非空才覆盖：未设置或为空串的
// 环境变量不改动配置（compose 的 .env 以空值表示「不覆盖」）。
func TestApplyEnvOverridesEmptyDoesNotOverride(t *testing.T) {
	clearOverrideEnv(t) // 封闭环境：先于本用例的 t.Setenv
	t.Setenv("QST_SECRET", "")
	t.Setenv("QST_DB_DSN", "")
	t.Setenv("QST_REDIS_ADDR", "")

	cfg := &ProjectConfig{}
	cfg.App.Env = "local"
	cfg.App.Secret = "toml-secret"
	cfg.Data.Redis.Addr = "127.0.0.1:6379"

	require.NoError(t, ApplyEnvOverrides(cfg))

	assert.Equal(t, "local", cfg.App.Env, "未设置的环境变量不覆盖")
	assert.Equal(t, "toml-secret", cfg.App.Secret)
	assert.Equal(t, "127.0.0.1:6379", cfg.Data.Redis.Addr)
	assert.Empty(t, cfg.Data.Persistent.Connects, "DSN 为空不得追加 platform 连接")
}

// TestApplyEnvOverridesRedisPasswordAndDB Redis 密码与库号同样作用于五处
// redis 段；未设置的地址项保持配置值。
func TestApplyEnvOverridesRedisPasswordAndDB(t *testing.T) {
	clearOverrideEnv(t) // 封闭环境：先于本用例的 t.Setenv
	t.Setenv("QST_REDIS_PASSWORD", "env-password")
	t.Setenv("QST_REDIS_DB", "5")

	cfg := &ProjectConfig{}
	for _, r := range redisConfigs(cfg) {
		r.Addr = "127.0.0.1:6379"
		r.Password = "toml-password"
		r.DB = 1
	}

	require.NoError(t, ApplyEnvOverrides(cfg))

	for i, r := range redisConfigs(cfg) {
		assert.Equal(t, "127.0.0.1:6379", r.Addr, "redis 段[%d]：未设置地址不得改动", i)
		assert.Equal(t, "env-password", r.Password, "redis 段[%d] 的密码应为环境值", i)
		assert.Equal(t, 5, r.DB, "redis 段[%d] 的库号应为环境值", i)
	}
}

// TestApplyEnvOverridesRejectsInvalidNumber 数值项非法取值报错并点名环境变量
// （启动即报，不静默取零）。
func TestApplyEnvOverridesRejectsInvalidNumber(t *testing.T) {
	clearOverrideEnv(t) // 封闭环境：先于本用例的 t.Setenv
	for _, tc := range []struct{ name, value string }{
		{"QST_REDIS_DB", "five"},
		{"QST_IDGEN_WORKER_ID", "two"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.name, tc.value)

			err := ApplyEnvOverrides(&ProjectConfig{})

			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.name)
		})
	}
}

// TestApplyEnvOverridesDriver driver 覆盖的落点：既有 platform 连接只改 driver
// （DSN 保持）；追加的连接取环境 driver；只给 driver 而没有 platform 连接时
// 不追加——不凭空造出一条没有 DSN 的连接。
func TestApplyEnvOverridesDriver(t *testing.T) {
	clearOverrideEnv(t) // 封闭环境：先于本用例的 t.Setenv
	t.Run("existing connect", func(t *testing.T) {
		t.Setenv("QST_DB_DRIVER", "mysql")
		cfg := &ProjectConfig{}
		cfg.Data.Persistent.Connects = []dBConnectConfig{{Name: "platform", Driver: "postgres", Dsn: "toml-dsn"}}

		require.NoError(t, ApplyEnvOverrides(cfg))

		assert.Equal(t, dBConnectConfig{Name: "platform", Driver: "mysql", Dsn: "toml-dsn"}, cfg.Data.Persistent.Connects[0])
	})

	t.Run("appended connect", func(t *testing.T) {
		t.Setenv("QST_DB_DRIVER", "mysql")
		t.Setenv("QST_DB_DSN", "env-dsn")
		cfg := &ProjectConfig{}

		require.NoError(t, ApplyEnvOverrides(cfg))

		require.Len(t, cfg.Data.Persistent.Connects, 1)
		assert.Equal(t, "mysql", cfg.Data.Persistent.Connects[0].Driver)
	})

	t.Run("driver without platform connect", func(t *testing.T) {
		t.Setenv("QST_DB_DRIVER", "mysql")
		cfg := &ProjectConfig{}

		require.NoError(t, ApplyEnvOverrides(cfg))

		assert.Empty(t, cfg.Data.Persistent.Connects, "只给 driver 不得追加没有 DSN 的连接")
	})
}

// TestApplyEnvOverridesReadsSecretFile 环境变量值为 file:<路径> 时取文件内容
// （去首尾空白）作为配置值（Docker secrets 约定）。
func TestApplyEnvOverridesReadsSecretFile(t *testing.T) {
	clearOverrideEnv(t) // 封闭环境：先于本用例的 t.Setenv
	secret := filepath.Join(t.TempDir(), "dsn")
	require.NoError(t, os.WriteFile(secret, []byte("  dsn-from-secret\n"), 0o600))
	t.Setenv("QST_DB_DSN", "file:"+secret)

	cfg := &ProjectConfig{}

	require.NoError(t, ApplyEnvOverrides(cfg))

	require.Len(t, cfg.Data.Persistent.Connects, 1)
	assert.Equal(t, "dsn-from-secret", cfg.Data.Persistent.Connects[0].Dsn)
}

// TestApplyEnvOverridesSecretFileMissingErrors 引用的 secrets 文件不存在：报错
// 点名环境变量与路径，不得静默成空串。
func TestApplyEnvOverridesSecretFileMissingErrors(t *testing.T) {
	clearOverrideEnv(t) // 封闭环境：先于本用例的 t.Setenv
	missing := filepath.Join(t.TempDir(), "missing")
	t.Setenv("QST_DB_DSN", "file:"+missing)

	err := ApplyEnvOverrides(&ProjectConfig{})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "QST_DB_DSN")
	assert.Contains(t, err.Error(), missing)
}

// TestResolveSecretRejectsEmptyFile 引用的文件存在但去空白后为空：报错——
// 引用了却取不到值属部署错误，静默成空串会把密码/密钥变成空值。
func TestResolveSecretRejectsEmptyFile(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "empty")
	require.NoError(t, os.WriteFile(empty, []byte("  \n"), 0o600))

	_, err := resolveSecret("file:" + empty)

	require.Error(t, err)
	assert.Contains(t, err.Error(), empty)
}

// TestApplyEnvOverridesNilConfig nil 配置无事可做。
func TestApplyEnvOverridesNilConfig(t *testing.T) {
	assert.NoError(t, ApplyEnvOverrides(nil))
}

// TestClearOverrideEnvClosesEnvironment 封闭辅助函数把环境里已有的 QST_* 变量
// 全部置空（含用例清单之外的名字）与前缀选择变量，非 QST_ 前缀的变量不受影响。
func TestClearOverrideEnvClosesEnvironment(t *testing.T) {
	t.Setenv("QST_TEST_PROBE", "leaked-from-shell")
	t.Setenv("UNRELATED_TEST_PROBE", "keep-me")

	clearOverrideEnv(t)

	assert.Empty(t, os.Getenv("QST_TEST_PROBE"), "QST_* 变量应被置空")
	assert.Empty(t, os.Getenv("QST_ENV_PREFIX"), "前缀选择变量应被复位")
	assert.Equal(t, "keep-me", os.Getenv("UNRELATED_TEST_PROBE"), "其它变量不受影响")
}

// TestApplyEnvOverridesBlankDoesNotOverride 纯空白的环境变量值视为未设置：不改动
// 配置（数值项也不报「须为整数」）、不追加 platform 连接——compose 的 .env 里
// 只有空白字符的值与留空同义。
func TestApplyEnvOverridesBlankDoesNotOverride(t *testing.T) {
	clearOverrideEnv(t) // 封闭环境：先于本用例的 t.Setenv
	t.Setenv("QST_SECRET", "   ")
	t.Setenv("QST_REDIS_ADDR", "\t ")
	t.Setenv("QST_REDIS_DB", "  ")
	t.Setenv("QST_IDGEN_WORKER_ID", " \n ")
	t.Setenv("QST_DB_DSN", "\t")

	cfg := &ProjectConfig{}
	cfg.App.Secret = "toml-secret"
	cfg.App.IDGenWorkerID = 7
	cfg.Data.Redis.Addr = "127.0.0.1:6379"
	cfg.Data.Redis.DB = 3

	require.NoError(t, ApplyEnvOverrides(cfg))

	assert.Equal(t, "toml-secret", cfg.App.Secret, "纯空白值不得覆盖字符串项")
	assert.Equal(t, int64(7), cfg.App.IDGenWorkerID, "纯空白值不得覆盖数值项")
	assert.Equal(t, "127.0.0.1:6379", cfg.Data.Redis.Addr)
	assert.Equal(t, 3, cfg.Data.Redis.DB)
	assert.Empty(t, cfg.Data.Persistent.Connects, "纯空白的 DSN 不得追加 platform 连接")
}

// TestApplyEnvOverridesRejectsOutOfRange 数值范围校验：QST_REDIS_DB 不得为负；
// QST_IDGEN_WORKER_ID 须在 0–1023。越界为启动错误并点名变量；边界值放行。
func TestApplyEnvOverridesRejectsOutOfRange(t *testing.T) {
	clearOverrideEnv(t) // 封闭环境：先于本用例的 t.Setenv
	for _, tc := range []struct{ name, value string }{
		{"QST_REDIS_DB", "-1"},
		{"QST_IDGEN_WORKER_ID", "-1"},
		{"QST_IDGEN_WORKER_ID", "1024"},
	} {
		t.Run(tc.name+"="+tc.value, func(t *testing.T) {
			t.Setenv(tc.name, tc.value)

			err := ApplyEnvOverrides(&ProjectConfig{})

			require.Error(t, err, "越界取值应报错")
			assert.Contains(t, err.Error(), tc.name, "错误应点名环境变量")
		})
	}

	t.Run("边界值放行", func(t *testing.T) {
		t.Setenv("QST_REDIS_DB", "0")
		t.Setenv("QST_IDGEN_WORKER_ID", "0")
		cfg := &ProjectConfig{}
		require.NoError(t, ApplyEnvOverrides(cfg))
		assert.Equal(t, 0, cfg.Data.Redis.DB)
		assert.Equal(t, int64(0), cfg.App.IDGenWorkerID)

		t.Setenv("QST_IDGEN_WORKER_ID", "1023")
		cfg = &ProjectConfig{}
		require.NoError(t, ApplyEnvOverrides(cfg))
		assert.Equal(t, int64(1023), cfg.App.IDGenWorkerID)
	})
}

// TestApplyEnvOverridesCustomPrefix 前缀可配置：QST_ENV_PREFIX 指定项目前缀后，
// 覆盖变量改按 <前缀>_* 读取（缺省 QST_ 不再生效）——克隆项目可保留自有品牌
// 的变量名。前缀取值先去首尾空白；设为空白等价于缺省。
func TestApplyEnvOverridesCustomPrefix(t *testing.T) {
	clearOverrideEnv(t, "ABC") // 封闭环境：QST_* 与 ABC_* 一并封闭

	t.Setenv("QST_SECRET", "default-prefix-secret")
	t.Setenv("ABC_SECRET", "custom-prefix-secret")
	t.Setenv("QST_ENV_PREFIX", "ABC")

	cfg := &ProjectConfig{}
	require.NoError(t, ApplyEnvOverrides(cfg))
	assert.Equal(t, "custom-prefix-secret", cfg.App.Secret, "自定义前缀生效、缺省前缀不再读取")

	t.Run("前缀空白折叠", func(t *testing.T) {
		clearOverrideEnv(t)
		t.Setenv("QST_ENV_PREFIX", "  ABC  ")
		t.Setenv("ABC_SECRET", "trimmed-prefix-secret")

		cfg := &ProjectConfig{}
		require.NoError(t, ApplyEnvOverrides(cfg))
		assert.Equal(t, "trimmed-prefix-secret", cfg.App.Secret, "前缀应去首尾空白")
	})

	t.Run("前缀缺省回退", func(t *testing.T) {
		clearOverrideEnv(t)
		t.Setenv("QST_ENV_PREFIX", "   ")
		t.Setenv("QST_SECRET", "fallback-default")

		cfg := &ProjectConfig{}
		require.NoError(t, ApplyEnvOverrides(cfg))
		assert.Equal(t, "fallback-default", cfg.App.Secret, "前缀为空白时回退缺省 QST")
	})
}

// TestApplyEnvOverridesCustomPrefixNumberError 自定义前缀下数值越界的报错点名
// 实际变量名（含自定义前缀）。
func TestApplyEnvOverridesCustomPrefixNumberError(t *testing.T) {
	clearOverrideEnv(t, "ABC")
	t.Setenv("QST_ENV_PREFIX", "ABC")
	t.Setenv("ABC_IDGEN_WORKER_ID", "2048")

	err := ApplyEnvOverrides(&ProjectConfig{})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "ABC_IDGEN_WORKER_ID", "报错应点名自定义前缀的变量")
}
