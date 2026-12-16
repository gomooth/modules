package config

import (
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/gomooth/xerror"
)

// 环境变量覆盖的前缀约定：覆盖变量形如 <前缀>_<后缀>。前缀经
// QST_ENV_PREFIX 指定（trim 后非空生效），未指定取缺省 QST——克隆项目可
// 保留自有品牌的变量名（如 DEPLOYX_SECRET），同机多实例也不互扰。
const (
	// defaultEnvPrefix 缺省前缀（QST_ENV_PREFIX 未设置或为空白时生效）
	defaultEnvPrefix = "QST"
	// envPrefixSelector 前缀选择变量名（固定名，自身不带前缀）
	envPrefixSelector = "QST_ENV_PREFIX"
)

// 覆盖变量的后缀名（拼接在前缀之后；完整变量名运行期经 envKey 生成）。
const (
	envSuffixAppEnv        = "APP_ENV"
	envSuffixSecret        = "SECRET"
	envSuffixAdminAccount  = "ADMIN_ACCOUNT"
	envSuffixAdminPassword = "ADMIN_PASSWORD"
	envSuffixIDGenWorkerID = "IDGEN_WORKER_ID"
	envSuffixEncryptionKey = "ENCRYPTION_KEY"
	envSuffixDBDriver      = "DB_DRIVER"
	envSuffixDBDsn         = "DB_DSN"
	envSuffixRedisAddr     = "REDIS_ADDR"
	envSuffixRedisPassword = "REDIS_PASSWORD"
	envSuffixRedisDB       = "REDIS_DB"
)

// platform 连接名，及环境变量追加该连接时的内置默认值（与
// config.example.toml 的 platform 连接取值一致）。
const (
	platformConnectName        = "platform"
	platformDefaultDriver      = "mysql"
	platformDefaultMaxIdle     = 10
	platformDefaultMaxOpen     = 100
	platformDefaultMaxLifeTime = 3600
)

// secretFilePrefix secrets 文件引用前缀：值为 file:<路径> 时取文件内容
// （Docker secrets 约定）。
const secretFilePrefix = "file:"

// envPrefix 取当前覆盖前缀：QST_ENV_PREFIX 去 首尾空白，空白（未设置或纯
// 空白）回退缺省 QST。每次调用读取——热重载走同一入口，前缀改后同样生效。
func envPrefix() string {
	p := strings.TrimSpace(os.Getenv(envPrefixSelector))
	if p == "" {
		return defaultEnvPrefix
	}
	return p
}

// envKey 拼完整覆盖变量名：<前缀>_<后缀>。
func envKey(suffix string) string {
	return envPrefix() + "_" + suffix
}

// ApplyEnvOverrides 用环境变量覆盖配置中的启动必需项，优先级：环境变量 >
// 配置文件 > 内置默认。覆盖变量前缀经 QST_ENV_PREFIX 配置（缺省 QST），
// 经 docker compose / Docker secrets 注入，不依赖配置中心。
//
// 规则：
//   - 非空才覆盖：未设置、为空串或纯空白的环境变量不改动配置；
//   - 值为 file:<路径> 时读取文件内容并去掉首尾空白（Docker secrets 约定），
//     文件缺失或为空均报错，不静默成空串；
//   - 数值项（<P>_REDIS_DB、<P>_IDGEN_WORKER_ID）非法取值或越界报错：
//     库号不得为负，机器 ID 须在 0–1023。
//
// 由 ParseConfig 在 validate 之前调用——校验看到的是最终值；热重载走同一
// 入口，故同样生效。
//
// 返回错误时 cfg 可能已被部分改写（排在出错变量之前的项已覆盖）——调用方
// 应丢弃该 cfg，不得继续使用（ParseConfig 出错即不换入全局配置）。
func ApplyEnvOverrides(cfg *ProjectConfig) error {
	if cfg == nil {
		return nil
	}

	// [app]
	if err := overrideStr(envKey(envSuffixAppEnv), &cfg.App.Env); err != nil {
		return err
	}
	if err := overrideStr(envKey(envSuffixSecret), &cfg.App.Secret); err != nil {
		return err
	}
	if err := overrideStr(envKey(envSuffixAdminAccount), &cfg.App.Admin.Account); err != nil {
		return err
	}
	if err := overrideStr(envKey(envSuffixAdminPassword), &cfg.App.Admin.Password); err != nil {
		return err
	}
	workerID, ok, err := envInt64(envKey(envSuffixIDGenWorkerID), idGenWorkerIDMin, idGenWorkerIDMax)
	if err != nil {
		return err
	}
	if ok {
		cfg.App.IDGenWorkerID = workerID
	}
	if err := overrideStr(envKey(envSuffixEncryptionKey), &cfg.App.EncryptionKey); err != nil {
		return err
	}

	// redis：地址 / 密码 / 库号同时作用于五处 redis 段
	if err := overrideStr(envKey(envSuffixRedisAddr),
		&cfg.Data.Redis.Addr,
		&cfg.Data.Locker.Redis.Addr,
		&cfg.Data.Cache.Redis.Addr,
		&cfg.Consumer.Redis.Addr,
		&cfg.Producer.Redis.Addr,
	); err != nil {
		return err
	}
	if err := overrideStr(envKey(envSuffixRedisPassword),
		&cfg.Data.Redis.Password,
		&cfg.Data.Locker.Redis.Password,
		&cfg.Data.Cache.Redis.Password,
		&cfg.Consumer.Redis.Password,
		&cfg.Producer.Redis.Password,
	); err != nil {
		return err
	}
	redisDB, ok, err := envInt64(envKey(envSuffixRedisDB), 0, redisDBMax)
	if err != nil {
		return err
	}
	if ok {
		cfg.Data.Redis.DB = int(redisDB)
		cfg.Data.Locker.Redis.DB = int(redisDB)
		cfg.Data.Cache.Redis.DB = int(redisDB)
		cfg.Consumer.Redis.DB = int(redisDB)
		cfg.Producer.Redis.DB = int(redisDB)
	}

	return applyDBEnv(cfg)
}

// applyDBEnv platform 连接的 DSN / driver 覆盖：按连接名定位；连接不存在且
// 给了 DSN 时按内置默认值追加一条（只给 driver 不追加——不造出没有 DSN 的
// 连接）。追加分支每次解析重放、不跨次累积——ParseConfig 每次从 TOML 全量
// 重建连接列表后再覆盖，热重载同理。
func applyDBEnv(cfg *ProjectConfig) error {
	dsn, hasDsn, err := envValue(envKey(envSuffixDBDsn))
	if err != nil {
		return err
	}
	driver, hasDriver, err := envValue(envKey(envSuffixDBDriver))
	if err != nil {
		return err
	}

	for i := range cfg.Data.Persistent.Connects {
		conn := &cfg.Data.Persistent.Connects[i]
		if conn.Name != platformConnectName {
			continue
		}
		if hasDriver {
			conn.Driver = driver
		}
		if hasDsn {
			conn.Dsn = dsn
		}
		return nil
	}
	if !hasDsn {
		return nil
	}
	if !hasDriver {
		driver = platformDefaultDriver
	}
	cfg.Data.Persistent.Connects = append(cfg.Data.Persistent.Connects, dBConnectConfig{
		Name:        platformConnectName,
		Dsn:         dsn,
		Driver:      driver,
		MaxIdle:     platformDefaultMaxIdle,
		MaxOpen:     platformDefaultMaxOpen,
		MaxLifeTime: platformDefaultMaxLifeTime,
	})
	return nil
}

// overrideStr 读取字符串型环境变量，非空时写入全部目标。
func overrideStr(name string, targets ...*string) error {
	v, ok, err := envValue(name)
	if err != nil || !ok {
		return err
	}
	for _, t := range targets {
		*t = v
	}
	return nil
}

// 数值型环境变量的取值范围。
const (
	// idGenWorkerIDMin / idGenWorkerIDMax 分布式 ID 机器 ID 的合法区间（雪花算法
	// 10 位机器位；与 global.InitIDGen 的越界判定同口径）
	idGenWorkerIDMin = 0
	idGenWorkerIDMax = 1023
	// redisDBMax Redis 库号上限：Redis 自身按 databases 配置限制可用库号（缺省
	// 16），越库号连接时即报错；此处只拦到 int32 范围，防 int 截断成负数
	redisDBMax = math.MaxInt32
)

// envInt64 读取整数型环境变量并校验取值范围 [min, max]：未设置、为空串或纯空白
// 时 ok=false；非法取值或越界报错并点名环境变量。
func envInt64(name string, min, max int64) (int64, bool, error) {
	v, ok, err := envValue(name)
	if err != nil || !ok {
		return 0, false, err
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0, false, xerror.Errorf("环境变量 %s 须为整数，实为 %q", name, v)
	}
	if n < min || n > max {
		return 0, false, xerror.Errorf("环境变量 %s 越界（允许 %d–%d），实为 %q", name, min, max, v)
	}
	return n, true, nil
}

// envValue 读取环境变量 name 并解析其中的 secrets 文件引用。未设置、为空串或
// 纯空白返回 ok=false（非空才覆盖——只有空白字符的值与留空同义，不得把配置
// 文件里的值改写成空白）。
func envValue(name string) (string, bool, error) {
	raw := os.Getenv(name)
	if strings.TrimSpace(raw) == "" {
		return "", false, nil
	}
	v, err := resolveSecret(raw)
	if err != nil {
		return "", false, xerror.Wrapf(err, "读取环境变量 %s 失败", name)
	}
	return v, true, nil
}

// resolveSecret 解析配置值中的 secrets 文件引用：形如 file:<路径> 的值读取
// 文件内容并去掉首尾空白，其余原样返回。文件缺失或内容为空均报错——引用了
// 却取不到值属部署错误，静默成空串会把密码 / 密钥变成空值。
func resolveSecret(v string) (string, error) {
	if !strings.HasPrefix(v, secretFilePrefix) {
		return v, nil
	}
	path := strings.TrimPrefix(v, secretFilePrefix)
	bs, err := os.ReadFile(path)
	if err != nil {
		return "", xerror.Wrapf(err, "读取 secrets 文件失败 %s", path)
	}
	content := strings.TrimSpace(string(bs))
	if content == "" {
		return "", xerror.Errorf("secrets 文件为空 %s", path)
	}
	return content, nil
}
