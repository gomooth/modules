package config

import (
	"reflect"
)

// 不可热重载字段（配置热重载边界）：以下段在构造期/装配期定型（端口
// 监听、isolation 路由前缀、会话 store 键空间、链路/指标装配、基础设施
// 连接、引擎接线）——watcher 重载 Swap 后新值对「每请求读」的件生效、
// 对「构造期快照」的件不生效（同进程半新半旧）。变更须重启。
// 清单与 docs/configuration.md「热重载边界」节对拍（守护测试：
// TestConfigReloadEnvChangeWarns）。
var unhotReloadable = []struct {
	path string
	same func(a, b *ProjectConfig) bool
}{
	{"app.env", func(a, b *ProjectConfig) bool { return a.App.Env == b.App.Env }},
	{"app.id", func(a, b *ProjectConfig) bool { return a.App.ID == b.App.ID }},
	{"app.secret", func(a, b *ProjectConfig) bool { return a.App.Secret == b.App.Secret }},
	{"app.session_mode", func(a, b *ProjectConfig) bool { return a.App.SessionMode == b.App.SessionMode }},
	{"app.access_token_ttl", func(a, b *ProjectConfig) bool { return a.App.AccessTokenTTL == b.App.AccessTokenTTL }},
	{"app.idgen_worker_id", func(a, b *ProjectConfig) bool { return a.App.IDGenWorkerID == b.App.IDGenWorkerID }},
	// 凭证加密密钥启动期注入 secrets（重载不重新注入）
	{"app.encryption_key", func(a, b *ProjectConfig) bool { return a.App.EncryptionKey == b.App.EncryptionKey }},
	// app.log 整段：级别在 logger 构造期烤进 handler（InitLogger 仅启动期
	// 调用，重载无人重建）——热改级别不生效且无告警曾是排障盲区
	{"app.log", func(a, b *ProjectConfig) bool { return reflect.DeepEqual(a.App.Log, b.App.Log) }},
	{"app.watch_config_enabled", func(a, b *ProjectConfig) bool { return a.App.WatchConfigEnabled == b.App.WatchConfigEnabled }},
	// 远程配置轮询间隔轮询器启动期读，改后需重启（DeepEqual 比较指向值：
	// 两次 Load 的指针必不同，指针身份比会同值误报——先例同 job.timeout）
	{"app.config_poll_interval", func(a, b *ProjectConfig) bool {
		return reflect.DeepEqual(a.App.ConfigPollInterval, b.App.ConfigPollInterval)
	}},
	{"app.pprof_enabled", func(a, b *ProjectConfig) bool { return a.App.PProfEnabled == b.App.PProfEnabled }},
	{"app.pprof_addr", func(a, b *ProjectConfig) bool { return a.App.PProfAddr == b.App.PProfAddr }},
	{"app.admin", func(a, b *ProjectConfig) bool { return reflect.DeepEqual(a.App.Admin, b.App.Admin) }},
	{"app.trace", func(a, b *ProjectConfig) bool { return reflect.DeepEqual(a.App.Trace, b.App.Trace) }},
	{"app.metrics", func(a, b *ProjectConfig) bool { return reflect.DeepEqual(a.App.Metrics, b.App.Metrics) }},
	{"server.user.addr", func(a, b *ProjectConfig) bool { return a.Server.User.Addr == b.Server.User.Addr }},
	{"server.admin.addr", func(a, b *ProjectConfig) bool { return a.Server.Admin.Addr == b.Server.Admin.Addr }},
	{"server.openapi.addr", func(a, b *ProjectConfig) bool { return a.Server.OpenAPI.Addr == b.Server.OpenAPI.Addr }},
	// 端口优雅关停预算在 Runner 构造期定值（重载无人重建端口运行器）
	{"server.shutdown_timeout", func(a, b *ProjectConfig) bool {
		return a.Server.ShutdownTimeoutSeconds == b.Server.ShutdownTimeoutSeconds
	}},
	{"server.user.isolation", func(a, b *ProjectConfig) bool { return a.Server.User.Isolation == b.Server.User.Isolation }},
	{"server.admin.isolation", func(a, b *ProjectConfig) bool { return a.Server.Admin.Isolation == b.Server.Admin.Isolation }},
	{"server.openapi.isolation", func(a, b *ProjectConfig) bool { return a.Server.OpenAPI.Isolation == b.Server.OpenAPI.Isolation }},
	{"server.user.session.db", func(a, b *ProjectConfig) bool { return a.Server.User.Session.DB == b.Server.User.Session.DB }},
	{"server.admin.session.db", func(a, b *ProjectConfig) bool { return a.Server.Admin.Session.DB == b.Server.Admin.Session.DB }},
	// cache 整段挂载期构造（连接、时长与路由规则随缓存件定型）——不可热
	{"server.user.cache", func(a, b *ProjectConfig) bool { return reflect.DeepEqual(a.Server.User.Cache, b.Server.User.Cache) }},
	{"server.admin.cache", func(a, b *ProjectConfig) bool { return reflect.DeepEqual(a.Server.Admin.Cache, b.Server.Admin.Cache) }},
	{"server.openapi.cache", func(a, b *ProjectConfig) bool {
		return reflect.DeepEqual(a.Server.OpenAPI.Cache, b.Server.OpenAPI.Cache)
	}},
	// rate_limit 限额挂载期读（enabled 每请求读=真可热，字段级拆分不误报）
	{"server.user.rate_limit.ip_per_minute", func(a, b *ProjectConfig) bool {
		return a.Server.User.RateLimit.IPPerMinute == b.Server.User.RateLimit.IPPerMinute
	}},
	{"server.user.rate_limit.account_per_minute", func(a, b *ProjectConfig) bool {
		return a.Server.User.RateLimit.AccountPerMinute == b.Server.User.RateLimit.AccountPerMinute
	}},
	{"server.admin.rate_limit.ip_per_minute", func(a, b *ProjectConfig) bool {
		return a.Server.Admin.RateLimit.IPPerMinute == b.Server.Admin.RateLimit.IPPerMinute
	}},
	{"server.admin.rate_limit.account_per_minute", func(a, b *ProjectConfig) bool {
		return a.Server.Admin.RateLimit.AccountPerMinute == b.Server.Admin.RateLimit.AccountPerMinute
	}},
	// 幂等窗口挂载期定值（enabled 每请求读=真可热，字段级拆分不误报）
	{"server.openapi.idempotency.window_seconds", func(a, b *ProjectConfig) bool {
		return a.Server.OpenAPI.Idempotency.WindowSeconds == b.Server.OpenAPI.Idempotency.WindowSeconds
	}},
	{"data.persistent", func(a, b *ProjectConfig) bool { return reflect.DeepEqual(a.Data.Persistent, b.Data.Persistent) }},
	{"data.redis", func(a, b *ProjectConfig) bool { return reflect.DeepEqual(a.Data.Redis, b.Data.Redis) }},
	{"data.locker", func(a, b *ProjectConfig) bool { return reflect.DeepEqual(a.Data.Locker, b.Data.Locker) }},
	{"data.cache", func(a, b *ProjectConfig) bool { return reflect.DeepEqual(a.Data.Cache, b.Data.Cache) }},
	{"consumer.engine", func(a, b *ProjectConfig) bool { return a.Consumer.Engine == b.Consumer.Engine }},
	{"consumer.kafka", func(a, b *ProjectConfig) bool { return reflect.DeepEqual(a.Consumer.Kafka, b.Consumer.Kafka) }},
	{"consumer.redis", func(a, b *ProjectConfig) bool { return reflect.DeepEqual(a.Consumer.Redis, b.Consumer.Redis) }},
	{"consumer.httpsqs", func(a, b *ProjectConfig) bool { return reflect.DeepEqual(a.Consumer.HTTPSQS, b.Consumer.HTTPSQS) }},
	{"consumer.rabbitmq", func(a, b *ProjectConfig) bool { return reflect.DeepEqual(a.Consumer.RabbitMQ, b.Consumer.RabbitMQ) }},
	{"producer.engine", func(a, b *ProjectConfig) bool { return a.Producer.Engine == b.Producer.Engine }},
	{"producer.kafka", func(a, b *ProjectConfig) bool { return reflect.DeepEqual(a.Producer.Kafka, b.Producer.Kafka) }},
	{"producer.redis", func(a, b *ProjectConfig) bool { return reflect.DeepEqual(a.Producer.Redis, b.Producer.Redis) }},
	{"producer.httpsqs", func(a, b *ProjectConfig) bool { return reflect.DeepEqual(a.Producer.HTTPSQS, b.Producer.HTTPSQS) }},
	{"producer.rabbitmq", func(a, b *ProjectConfig) bool { return reflect.DeepEqual(a.Producer.RabbitMQ, b.Producer.RabbitMQ) }},
	// 超时在 crontab 启动期读入任务包装链，重载无人重建包装链
	{"job.timeout", func(a, b *ProjectConfig) bool { return reflect.DeepEqual(a.Job.Timeout, b.Job.Timeout) }},
	// 模块私有配置整段——声明结构体与 Extras 一并——首版整段不可热，
	// 模块按构造期快照消费
	{"modules", func(a, b *ProjectConfig) bool { return reflect.DeepEqual(a.Modules, b.Modules) }},
}

// DiffUnhotReloadable 返回 old→new 间发生变化的不可热重载字段路径列表
// （空=纯可热变更，重载即全生效）。热重载回调据此告警「需重启」。
func DiffUnhotReloadable(old, cur *ProjectConfig) []string {
	if old == nil || cur == nil {
		return nil
	}
	var changed []string
	for _, f := range unhotReloadable {
		if !f.same(old, cur) {
			changed = append(changed, f.path)
		}
	}
	return changed
}
