package config

import "time"

// 数值配置键的缺省值与取值方法集中处：缺省数字只此一份，消费点统一经取值
// 方法读取。取值口径：未配置（零值）或 <=0 取缺省（会话 DB 例外——仅 0 视为
// 未配置），显式配置的原值透传；本文件只补缺省、不做取值校验。
// example（storage/config/config.example.toml）里的数字与这里的常量由
// TestExampleDefaultNumbersMatchConstants 对齐守护。

// 数值键缺省常量：每项注明所属键与生效条件。
const (
	// DefaultMaxBodyBytes 请求体上限缺省 10MiB：[server].max_body_bytes 未配置或 <=0 时生效。
	DefaultMaxBodyBytes int64 = 10 << 20

	// DefaultShutdownTimeoutSeconds 端口优雅关停超时缺省 10 秒：[server].shutdown_timeout 未配置或 <=0 时生效。
	DefaultShutdownTimeoutSeconds = 10

	// DefaultIdempotencyWindowSeconds 开放面幂等判重窗口缺省 24 小时：[server.openapi.idempotency].window_seconds 未配置或 <=0 时生效。
	DefaultIdempotencyWindowSeconds = 86400

	// DefaultAccessTokenTTLSeconds 无状态 access 令牌寿命缺省 30 分钟：[app].access_token_ttl 未配置或 <=0 时生效。
	DefaultAccessTokenTTLSeconds = 1800

	// DefaultConfigPollIntervalSeconds 远程配置轮询间隔缺省 60 秒：[app].config_poll_interval 未配置（nil）时生效；显式 0 = 关闭轮询。
	DefaultConfigPollIntervalSeconds = 60

	// DefaultLoginRateIPPerMinute 登录限流单 IP 每分钟缺省 10 次：[server.<port>].rate_limit.ip_per_minute 未配置或 <=0 时生效。
	DefaultLoginRateIPPerMinute int64 = 10

	// DefaultLoginRateAccountPerMinute 登录限流单账号每分钟缺省 5 次：[server.<port>].rate_limit.account_per_minute 未配置或 <=0 时生效。
	DefaultLoginRateAccountPerMinute int64 = 5

	// DefaultUserSessionRedisDB 用户端会话 Redis DB 缺省 10：[server.user.session].db 未配置（0）时生效——键空间按端口隔离。
	DefaultUserSessionRedisDB = 10

	// DefaultAdminSessionRedisDB 管理端会话 Redis DB 缺省 11：[server.admin.session].db 未配置（0）时生效。
	DefaultAdminSessionRedisDB = 11

	// DefaultHTTPCacheTTLSeconds HTTP 缓存段级缺省时长 5 分钟：[server.<port>.cache].default_ttl 未配置或 <=0 时生效（与依赖包内建缺省一致）。
	DefaultHTTPCacheTTLSeconds = 300

	// DefaultJobTimeout 定时任务单轮执行超时缺省 1 小时：[job].timeout 未配置（nil）时生效；显式 0 = 关闭超时。
	DefaultJobTimeout = 3600 * time.Second

	// MaxIDGenWorkerID 分布式 ID 生成器机器 ID 上界：[app].idgen_worker_id 合法取值 0-1023，越界启动报错。
	MaxIDGenWorkerID = 1023
)

// MaxBodyBytesOrDefault 请求体上限（[server].max_body_bytes，字节，三端口共用）：
// 未配置或 <=0 取 DefaultMaxBodyBytes。每次请求读取，热重载即时生效。
func (c *ProjectConfig) MaxBodyBytesOrDefault() int64 {
	if c.Server.MaxBodyBytes <= 0 {
		return DefaultMaxBodyBytes
	}
	return c.Server.MaxBodyBytes
}

// AccessTokenTTLOrDefault 无状态 access 令牌寿命（[app].access_token_ttl，整数
// 秒）：未配置或 <=0 取 DefaultAccessTokenTTLSeconds。挂载期定值，不参与热重载。
func (c *ProjectConfig) AccessTokenTTLOrDefault() time.Duration {
	if c.App.AccessTokenTTL <= 0 {
		return DefaultAccessTokenTTLSeconds * time.Second
	}
	return time.Duration(c.App.AccessTokenTTL) * time.Second
}

// ConfigPollIntervalOrDefault 远程配置轮询间隔（[app].config_poll_interval，
// 整数秒）：未配置（nil）取 DefaultConfigPollIntervalSeconds；非 nil 原值返回
// ——显式 0 = 关闭轮询，原样返回不改写。轮询器启动期读，改动需重启。
func (c *ProjectConfig) ConfigPollIntervalOrDefault() time.Duration {
	if c.App.ConfigPollInterval == nil {
		return DefaultConfigPollIntervalSeconds * time.Second
	}
	return time.Duration(*c.App.ConfigPollInterval) * time.Second
}

// UserSessionRedisDB 用户端会话 Redis DB（[server.user.session].db）：0（未配置）
// 取 DefaultUserSessionRedisDB——不同 DB 即键空间隔离，同一用户两端登录互不顶号。
func (c *ProjectConfig) UserSessionRedisDB() int {
	if c.Server.User.Session.DB == 0 {
		return DefaultUserSessionRedisDB
	}
	return c.Server.User.Session.DB
}

// AdminSessionRedisDB 管理端会话 Redis DB（[server.admin.session].db）：0（未配置）
// 取 DefaultAdminSessionRedisDB，语义同 UserSessionRedisDB。
func (c *ProjectConfig) AdminSessionRedisDB() int {
	if c.Server.Admin.Session.DB == 0 {
		return DefaultAdminSessionRedisDB
	}
	return c.Server.Admin.Session.DB
}

// IdempotencyWindowOrDefault 开放面幂等判重窗口（[server.openapi.idempotency].
// window_seconds，整数秒）：未配置或 <=0 取 DefaultIdempotencyWindowSeconds。
// 挂载期定值，不参与热重载（enabled 每请求读）。
func (c *ProjectConfig) IdempotencyWindowOrDefault() time.Duration {
	window := c.Server.OpenAPI.Idempotency.WindowSeconds
	if window <= 0 {
		window = DefaultIdempotencyWindowSeconds
	}
	return time.Duration(window) * time.Second
}

// IPPerMinuteOrDefault 登录限流单 IP 每分钟次数（[server.<port>].rate_limit.
// ip_per_minute）：未配置或 <=0 取 DefaultLoginRateIPPerMinute。
func (r rateLimitConfig) IPPerMinuteOrDefault() int64 {
	if r.IPPerMinute <= 0 {
		return DefaultLoginRateIPPerMinute
	}
	return r.IPPerMinute
}

// AccountPerMinuteOrDefault 登录限流单账号每分钟次数（[server.<port>].rate_limit.
// account_per_minute）：未配置或 <=0 取 DefaultLoginRateAccountPerMinute。
func (r rateLimitConfig) AccountPerMinuteOrDefault() int64 {
	if r.AccountPerMinute <= 0 {
		return DefaultLoginRateAccountPerMinute
	}
	return r.AccountPerMinute
}

// DefaultTTLOrDefault HTTP 缓存段级缺省时长（[server.<port>.cache].default_ttl，
// 整数秒）：未配置或 <=0 取 DefaultHTTPCacheTTLSeconds，规则级未写 ttl 时回落到此。
func (c HTTPCacheConfig) DefaultTTLOrDefault() time.Duration {
	if c.DefaultTTL <= 0 {
		return DefaultHTTPCacheTTLSeconds * time.Second
	}
	return time.Duration(c.DefaultTTL) * time.Second
}

// TTLOrDefault HTTP 缓存规则级时长（[server.<port>.cache.rules].ttl，整数秒）：
// 未写或 <=0 回落到段级缺省 sectionDefault（取 DefaultTTLOrDefault 的结果）。
func (r HTTPCacheRule) TTLOrDefault(sectionDefault time.Duration) time.Duration {
	if r.TTL > 0 {
		return time.Duration(r.TTL) * time.Second
	}
	return sectionDefault
}

// TimeoutOrDefault 定时任务单轮执行超时（[job].timeout）：未配置（nil）取
// DefaultJobTimeout；非 nil 原值返回——显式 0 = 关闭超时，原样返回不改写。
// 启动期读入任务包装链，改动需重启。
func (j jobConfig) TimeoutOrDefault() time.Duration {
	if j.Timeout == nil {
		return DefaultJobTimeout
	}
	return time.Duration(*j.Timeout) * time.Second
}
