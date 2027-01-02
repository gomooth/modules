package config

import (
	"sort"
	"time"

	"server-api/internal/logger"
)

// ProjectConfig 项目配置（config.toml 顶层结构）。
type ProjectConfig struct {
	// 服务配置
	Server struct {
		// MaxBodyBytes 请求体上限（字节，三端口共用）：<=0 取 10MiB；每次请求
		// 读取，热重载即时生效（见 internal/httpserver BodyLimit）
		MaxBodyBytes int64 `toml:"max_body_bytes"`

		// ShutdownTimeoutSeconds 端口优雅关停超时（秒，三端口共用）：<=0 取
		// 10；挂载期读取、不参与热重载（改后需重启）。须小于全局关停预算
		// （framework manager 缺省 30 秒）——端口预算吃满时全局预算已先过期
		ShutdownTimeoutSeconds int `toml:"shutdown_timeout"`

		// User 用户端端口（:8000，面向登录用户，JWT 鉴权独立）
		User httpServerConfig `toml:"user"`

		// Admin 管理端端口（:8001，面向管理后台，JWT 鉴权独立）
		Admin httpServerConfig `toml:"admin"`

		// Resource 上传等静态资源配置（端口共享：上传域名与目录不属任何端口）
		Resource struct {
			Host string `toml:"host"` // 资源域名
			Path string `toml:"path"` // 资源上传目录
		} `toml:"resource"`

		// OpenAPI 三方开放面（:8002，AppID + 签名）
		OpenAPI struct {
			Addr string `toml:"addr"`
			Host string `toml:"host"`

			// 签名调试（仅非生产环境使用）
			SignDebugEnabled bool   `toml:"sign_debug_enabled"`
			SignDebugAppID   string `toml:"sign_debug_app_id"` // 默认 "sign-debugger"
			SignDebugSecret  string `toml:"sign_debug_secret"` // 默认 "sign-debugger-secret"

			// Isolation 端口隔离模式（openapi 缺省 domain：三方开放面按独立
			// 域名部署，URL 无端口段；显式 path 则带 /openapi 前缀）。
			// 合法值与语义同 httpServerConfig.Isolation。
			Isolation string `toml:"isolation"`

			// Idempotency 幂等键（[server.openapi].idempotency；enabled 缺省
			// 关、显式开。仅 Redis 启用环境生效；window 挂载期定值、enabled
			// 每请求读热更）
			Idempotency struct {
				Enabled       bool `toml:"enabled"`
				WindowSeconds int  `toml:"window_seconds"` // 判重窗口（秒），<=0 取 86400
			} `toml:"idempotency"`

			// Cache 开放面 HTTP 缓存，与 user/admin 同构，缺省关、显式开，整段挂载期构造改后需重启
			Cache HTTPCacheConfig `toml:"cache"`
		} `toml:"openapi"`
	} `toml:"server"`

	// 数据
	Data struct {
		// 持久存储数据库
		Persistent struct {
			Enabled     bool `toml:"enabled"`      // 是否启用
			AutoMigrate bool `toml:"auto_migrate"` // 是否自动迁移

			Connects []dBConnectConfig `toml:"connects"` // db 连接
		} `toml:"persistent"`

		// redis 配置
		Redis redisConfig

		// locker 配置
		Locker struct {
			Enabled bool
			Engine  string
			Redis   redisConfig
		}

		// cache 配置
		Cache struct {
			Enabled bool
			Engine  string
			Redis   redisConfig
		}
	}

	// Modules 模块私有配置段（[modules.<name>]）
	Modules map[string]ModuleConfig `toml:"modules"`

	// Consumer 消费者配置
	Consumer consumerConfig `toml:"consumer"`
	// Producer
	Producer producerConfig `toml:"producer"`
	// Job 定时任务配置
	Job jobConfig `toml:"job"`

	// App 配置
	App struct {
		ID                 string `toml:"id"`
		Name               string `toml:"name"`
		Env                string `toml:"env"`                  // 环境标识（大小写不敏感）：prod/production=生产，local/localhost=本地，test/qa=测试；其余取值与未配置按生产形态处理（合法取值表见 env.go）
		WatchConfigEnabled bool   `toml:"watch_config_enabled"` // 监听配置文件变更，自动更新配置

		// ConfigPollInterval 远程配置轮询间隔（整数秒；仅 -conf 为远程 URL 时
		// 生效）：*int 指针区分未配置（nil，取缺省 DefaultConfigPollIntervalSeconds）
		// 与显式 0（关闭轮询）；改后需重启（不参与热重载）
		ConfigPollInterval *int `toml:"config_poll_interval"`

		// 会话形态（改后需重启）：stateless=无状态 access+refresh token 双轨
		// （access 短寿命，过期后凭 refresh token 调刷新端点换新，默认）；
		// stateful=有状态滑动过期（受保护路由命中顺延空闲窗口）
		SessionMode string `toml:"session_mode"`
		// 无状态 access 令牌寿命（整数秒；未配置或 <=0 取 1800 即 30 分钟）。登出只
		// 吊销刷新凭证，已签发的 access 在到期前仍可通过验签——残留窗口上限为此值加
		// 验签宽限（30 秒）；改后需重启（不参与热重载）
		AccessTokenTTL int `toml:"access_token_ttl"`
		// 密钥：jwt 认证等
		Secret string `toml:"secret"`

		// EncryptionKey 凭证加密密钥，见 docs/configuration.md：32 字节随机数的
		// base64；留空 = 不启用（凭证相关功能不可用，启动告警）
		EncryptionKey string `toml:"encryption_key"`

		// pprof 调试服务（默认关闭；启用后仅本机可达，goroutineleak 等运行期诊断）
		PProfEnabled bool   `toml:"pprof_enabled"`
		PProfAddr    string `toml:"pprof_addr"` // 默认 127.0.0.1:6060

		// IDGenWorkerID 分布式 ID 生成器机器 ID（0-1023；缺省 0=单进程形态
		// 合法值。多实例部署须各配不同值——同 ID 双实例序列独立必撞 ID；
		// 越界启动报错）
		IDGenWorkerID int64 `toml:"idgen_worker_id"`

		// 日志配置
		Log logger.LogConfig `toml:"log"`

		// 链路追踪配置
		Trace Trace `toml:"trace"`

		// 指标配置
		Metrics Metrics `toml:"metrics"`

		// 管理后台配置
		Admin struct {
			Account  string // 管理员帐号
			Password string // 管理员密码
		}
	}
}

// Trace 链路追踪配置（[app.trace]，装配见 internal/telemetry）。
type Trace struct {
	Enabled      bool    `toml:"enabled"`       // 是否启用链路追踪（关闭 = 全局 noop，零开销）
	OtlpEndpoint string  `toml:"otlp_endpoint"` // OTLP collector 地址（host:port，http:// 前缀自动剥离；空 = 不上报）
	SampleRatio  float64 `toml:"sample_ratio"`  // 采样率（0-1，越界解析期报错；0 = 全丢弃、1 = 全采样）
	DbSpan       bool    `toml:"db_span"`       // 是否生成数据库 span（GORM 插件）
	RedisSpan    bool    `toml:"redis_span"`    // 是否生成 Redis span（go-redis hook）
}

// Metrics 指标配置（[app.metrics]，装配见 internal/telemetry）。
// 本段不支持热重载（与 Trace 同）：provider 进程级单例，改动需重启。
type Metrics struct {
	Enabled      bool   `toml:"enabled"`       // 总开关（关闭 = 维持 noop，零开销）
	OtlpEndpoint string `toml:"otlp_endpoint"` // OTLP collector 地址（空 = 不上报；http:// 前缀自动剥离，语义同 trace）
	PromAddr     string `toml:"prom_addr"`     // Prometheus 出口地址（enabled 且非空才监听；默认 127.0.0.1:6061 仅本机）
}

// ShutdownTimeout 端口优雅关停超时（[server].shutdown_timeout，整数秒），
// 供三端口运行器构造时读取——挂载期定值，不参与热重载。
func (c *ProjectConfig) ShutdownTimeout() time.Duration {
	seconds := c.Server.ShutdownTimeoutSeconds
	if seconds <= 0 {
		seconds = DefaultShutdownTimeoutSeconds
	}
	return time.Duration(seconds) * time.Second
}

// DefaultExampleSecret example 出厂默认密钥（随模板仓公开；prod 环境
// 携带该值启动即报错——fail-secure 防呆，不换即可伪造凭证）。
const DefaultExampleSecret = "go-quick-server-template"

// httpServerConfig user/admin 端口共用结构：[server.user] 段的 audit 字段
// 不生效（审计中间件仅挂 admin 端口装配）——共用是结构冗余而非双端行为。
type httpServerConfig struct {
	Addr string `toml:"addr"`
	Host string `toml:"host"`

	// Cache 缓存配置
	Cache HTTPCacheConfig `toml:"cache"`

	// CORS 跨域白名单（[server.<port>].cors；prod 未配置 = 拒绝跨域 + 启动 warn）
	CORS corsConfig `toml:"cors"`

	// Session 会话配置：DB 为该端口会话 Redis DB（0 取端口默认：user=10、admin=11），
	// 不同 DB 即键空间隔离——同一用户两端登录互不顶号、注销不连坐
	Session sessionConfig `toml:"session"`

	// RateLimit 登录限流（[server.<port>].rate_limit；enabled 缺省=开）
	RateLimit rateLimitConfig `toml:"rate_limit"`

	// Audit 管理端审计（[server.admin].audit；enabled 默认关、显式开启；
	// 仅 admin 段使用——审计中间件只挂管理端端口）
	Audit auditConfig `toml:"audit"`

	// Isolation 端口隔离模式（[server.<port>].isolation；user/admin 段共用
	// 本结构，缺省 path）。path=目录隔离：同域名，URL 带 /admin /user 端口段
	// 网关按前缀路由；domain=域名隔离：独立域名承载，URL 无端口段。
	// 仅 ""/path/domain 合法（validate 启动报错）；不参与热重载，改后需重启。
	Isolation string `toml:"isolation"`
}

// auditConfig 管理端审计配置。Enabled 默认 false（用户裁定 2026-11-28：
// 默认关、显式开启、false 不迁移），TOML 缺省即零值=关；每请求读取
// （热更生效，见 modules/audit/internal/middleware）。表登记随启动态门控
// （见 modules/audit/migrate.go）——热开而未建表时写入走丢批路径。
type auditConfig struct {
	Enabled bool `toml:"enabled"`
}

// portIsolationEntry 端口隔离登记项：配置读取器 + 缺省模式。
type portIsolationEntry struct {
	get     func(c *ProjectConfig) string
	defPath bool
}

// serverIsolation 端口隔离模式登记表：端口名 →（配置读取器，缺省是否 path）。
// **单一权威处**：新增端口只需在此登记一行（连同 Server 结构加段与 Isolation
// 字段）——facepath 前缀求值、validate 取值校验（遍历本表）、未知端口 panic
// 清单（IsolationPorts 从本表派生）全部自动纳入，无第二份端口清单。
var serverIsolation = map[string]portIsolationEntry{
	"user":    {func(c *ProjectConfig) string { return c.Server.User.Isolation }, true},
	"admin":   {func(c *ProjectConfig) string { return c.Server.Admin.Isolation }, true},
	"openapi": {func(c *ProjectConfig) string { return c.Server.OpenAPI.Isolation }, false},
}

// ServerIsolation 解析端口隔离模式：返回（mode, ok）。mode 已解析缺省
// （"path"/"domain"）；空配置走登记表缺省（admin/user=path、openapi=domain）。
// 端口未登记 ok=false——调用方（facepath）fail-fast。
func ServerIsolation(c *ProjectConfig, port string) (mode string, ok bool) {
	e, ok := serverIsolation[port]
	if !ok {
		return "", false
	}
	if v := e.get(c); v != "" {
		return v, true
	}
	if e.defPath {
		return "path", true
	}
	return "domain", true
}

// IsolationPorts 已登记端口清单（从登记表键排序派生，供未知端口 panic 文案
// 动态生成——免手工维护第二份合法值列表）。
func IsolationPorts() []string {
	ports := make([]string, 0, len(serverIsolation))
	for p := range serverIsolation {
		ports = append(ports, p)
	}
	sort.Strings(ports)
	return ports
}

// rateLimitConfig 登录限流配置。Enabled 为 *bool：nil=默认开（安全默认），
// 显式 false 才关闭；限额 <=0 取默认（IP 10/min、账号 5/min）。
type rateLimitConfig struct {
	Enabled          *bool `toml:"enabled"`
	IPPerMinute      int64 `toml:"ip_per_minute"`
	AccountPerMinute int64 `toml:"account_per_minute"`
}

// CORS 配置（[server.<port>].cors）。Origins 形如 "https://admin.example.com"
// 或 "https://*.example.com"（单层子域通配，见 config.OriginMatcher）。
type corsConfig struct {
	Origins []string `toml:"origins"`
}

// ModuleConfig 模块私有配置。
type ModuleConfig struct {
	DBConnect string `toml:"db_connect"` // 数据库连接名（默认 platform；平台级键，模块结构体不得声明）
	// RedisConnect 模块 Redis 连接名：缺省 default，指向 [data.redis.connects]
	// 里的连接（平台级键，模块结构体不得声明）
	RedisConnect string `toml:"redis_connect"`
	// Config 模块声明了配置结构体（RegisterModuleConfig）时，段内键解码后的
	// 结构体值；未声明结构体的模块为 nil，段内键走 Extras。
	Config any `toml:"-"`
	// Extras 未声明结构体的模块：段内未被显式字段消费的键（经 collectModuleExtras
	// 收集）；声明了结构体的模块不再收进 Extras——键要么进结构体、要么告警。
	Extras map[string]interface{}
}

type sessionConfig struct {
	DB int `toml:"db"`
}

type dBConnectConfig struct {
	Name        string // 连接名称
	Dsn         string // 连接
	Driver      string `toml:"type"`          // 数据库类型
	MaxIdle     int    `toml:"max_idle"`      // 最大空闲连接数
	MaxOpen     int    `toml:"max_open"`      // 最大连接数
	LogMode     bool   `toml:"log_mode"`      // 是否打印SQL
	MaxLifeTime int    `toml:"max_life_time"` // 连接存活时间
}

// redisConfig Redis 连接配置（池行为由客户端缺省管理——历史 idle/active/
// wait/connect_timeout 四键全仓零消费已退役；存量配置带旧键忽略并告警）
type redisConfig struct {
	Enabled  bool   `toml:"enabled"`
	Addr     string `toml:"addr"` // 地址
	Password string `toml:"auth"` // 密码
	DB       int    `toml:"db"`   // 数据库

	// Connects 具名 Redis 连接：供模块经 redis_connect 按名取用（键形态与
	// 单连接键一致；模块未配置 redis_connect 时回落上级单连接键）
	Connects []redisConnectConfig `toml:"connects"`
}

// redisConnectConfig 具名 Redis 连接（[data.redis.connects]），键名同
// redisConfig 的单连接键。
type redisConnectConfig struct {
	Name     string `toml:"name"` // 连接名称
	Addr     string `toml:"addr"` // 地址
	Password string `toml:"auth"` // 密码
	DB       int    `toml:"db"`   // 数据库
}

// HTTPCacheScopePublic HTTP 缓存规则的公开路由作用域标识。
const HTTPCacheScopePublic = "public"

// HTTPCacheConfig 端口 HTTP 缓存配置（[server.<port>.cache]，三端口同构，
// 缺省关、显式开，整段挂载期构造改后需重启）。
type HTTPCacheConfig struct {
	Enabled    bool            `toml:"enabled"` // 缺省关，显式开
	Addr       string          `toml:"addr"`
	Password   string          `toml:"auth"`
	DB         int             `toml:"db"`
	DefaultTTL int             `toml:"default_ttl"` // 秒；<=0 取依赖包默认 5 分钟
	Rules      []HTTPCacheRule `toml:"rules"`
}

// HTTPCacheRule 端口 HTTP 缓存路由规则。
type HTTPCacheRule struct {
	Path      string   `toml:"path"`       // 路由模板（gin FullPath），精确或 path+"/" 前缀，多条命中取后者
	TTL       int      `toml:"ttl"`        // 秒；<=0 取 default_ttl
	ByUser    *bool    `toml:"by_user"`    // nil=按用户维度；false=已登录用户间共享
	SkipQuery []string `toml:"skip_query"` // 不计入缓存键的查询参数
	Scope     string   `toml:"scope"`      // ""=受保护路由；"public"=公开路由
}

// ByUserEnabled 规则是否按用户维度隔离缓存键（未写即 true）。
func (r HTTPCacheRule) ByUserEnabled() bool {
	if r.ByUser == nil {
		return true
	}
	return *r.ByUser
}

// IsPublic 规则是否作用于公开路由。
func (r HTTPCacheRule) IsPublic() bool {
	return r.Scope == HTTPCacheScopePublic
}

type consumerConfig struct {
	// Engine 消费引擎：redis（默认）/ kafka / httpsqs / rabbitmq
	Engine string `toml:"engine"`

	Kafka struct {
		Addrs []string `toml:"addrs"`
	}

	Redis redisConfig `toml:"redis"`

	HTTPSQS struct {
		Addr     string `toml:"addr"`    // 地址
		Password string `toml:"auth"`    // 密码
		Timeout  int64  `toml:"timeout"` // 连接超时时间
	} `toml:"httpsqs"`

	RabbitMQ struct {
		URL      string `toml:"url"`      // amqp://guest:guest@127.0.0.1:5672/
		Exchange string `toml:"exchange"` // 交换机（默认空=默认交换机，routing key 即 queue 名）
	} `toml:"rabbitmq"`
}

type producerConfig struct {
	// Engine 生产引擎：显式必填、无缺省（未配置即报错，防存量 kafka 部署静默切引擎）
	Engine string `toml:"engine"`

	Kafka struct {
		Addrs []string `toml:"addrs"`
	}

	Redis redisConfig `toml:"redis"`

	HTTPSQS struct {
		Addr       string `toml:"addr"`    // 地址
		Password   string `toml:"auth"`    // 密码
		TimeoutSec int64  `toml:"timeout"` // 连接超时时间（秒）
	} `toml:"httpsqs"`

	RabbitMQ struct {
		URL      string `toml:"url"`
		Exchange string `toml:"exchange"`
	} `toml:"rabbitmq"`
}

// jobConfig 定时任务配置（[job]）。Timeout 为 *int64：指针区分未配置（nil，取缺省
// DefaultJobTimeout）与显式 0（关闭）；启动期读入任务包装链，改动需重启。
type jobConfig struct {
	Timeout *int64 `toml:"timeout"`
}
