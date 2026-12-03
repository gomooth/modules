# 注意事项

> 通用组件访问方式与禁用行为见 `docs/architecture.md`「全局组件访问」；健康检查端点见 `docs/deployment.md`。本文仅列项目特有的陷阱与警告。

## 安全警告

- **JWT 密钥**：`app.secret` 必须改为强随机字符串，不要用默认值 `go-quick-server-template`
- **示例文件**：生产环境设置 `app.clear_example_file=true` 清理示例代码（未守护）
- **角色名称**：超级管理员角色为 `RoleSuper`（非 RoleAdmin）（守护测试：`TestAdminGuardFlow`）
- **OpenAPI 签名**：`appSecret` 存于 `open_apps` 表不可泄露；`sign-debugger` AppID 仅用于调试，生产环境确保不存在此记录；签名算法不加密传输内容，生产必须走 HTTPS（守护测试：`TestGuardChainShape`、`TestOpenAPPFirstByAppID`）

## 常见陷阱

- **Cache 禁用但代码使用**：DAO/Service 调用 `global.StringCacheManager()` 前未检查错误，导致运行时 panic（守护测试：`TestAccessorsDisabledReturnError`）
- **stateful 会话需 Redis**：`session_mode=stateful` 而 Redis 未启用时，登录/刷新/验签链返回明确错误（错误码 4001，指引启用 `[data.redis]` 后重启），无内存降级（守护测试：`TestStatefulStoresRedisDisabled`）
- **模式别名**：`cron`/`job`/`cronjob` 等效；`cmd`/`command` 等效（未守护）
- **配置文件删除**：`clear_config_file=true` 会删除本地配置文件，Docker 挂载卷时需注意（未守护）
- **热重载**：watch 配置目录，配置原子整体替换（并发安全）（守护测试：`TestSwapAtomicity`、`TestConcurrentSwapAndRead`、`TestFileServerWatchAfterRemoveRecreate`、`TestFileServerWatchAfterRenameReplace`）；DB/Redis 连接与 `[app.trace]`/`[app.metrics]`（provider 装配期固化）仍需重启生效（未守护）。限流/审计的 `enabled` 开关与 CORS 白名单热更生效（未守护）（审计建表随启动态，**启用审计需重启**（守护测试：`TestMigrateEnabledGate`））；限流**限额**挂载期定值，改动需重启（未守护）
- **OTLP 不可达**：`otlp_endpoint` 配了但 collector 连不上——不 crash、不阻塞启动（批量导出异步重试）（守护测试：`TestInitUnreachableEndpointStillSucceeds`）；错误经 otel ErrorHandler 收敛进 slog（`otel error` 行），排障先查 collector 可达性与 endpoint（`host:port`，`http://`/`https://` 前缀自动剥离）
- **MQ 链路传播口径**：kafka 经消息 header 双向传播（不改消息体）（未守护）；redis/httpsqs 仅对 **JSON 消息**生效——traceparent 等字段内嵌进 JSON payload，注入会向 payload **追加字段**（异构消费方需知晓解析时忽略未知字段）；业务代码向引擎 API 传 ctx 即自动传播（生产注入/消费提取），无需手工传字段（守护测试：`TestTraceMQRedisProducerMessageCarriesTraceparent`、`TestTraceMQRedisProduceSmoke`）
- **prod 必须配 `cors.origins`**：`[server.user/admin].cors` prod 未配置 = 跨域全拒（fail-secure）——前端跨域调不通先查这条（守护测试：`TestCORSModes`、`TestCORSNonProdAllowsAll`、`TestCORSPassesNoOriginRequests`、`TestOriginMatcher`）（启动时 warn 一条；非 prod 全放行，白名单支持热更（未守护），语义见 `docs/configuration.md`「CORS 跨域白名单」）
- **`[app.metrics]` 不热更**：改动需重启（MeterProvider 装配期固化）（未守护）；`prom_addr` 留空 = 不开启 Prometheus 出口（守护测试：`TestMetricsPromBuildsProvider`、`TestMetricsOTLPOnlyBuildsWithoutProm`、`TestMetricsDisabledKeepsNoop`），按示例段开启后 `/metrics` 默认仅本机 `127.0.0.1:6061`——暴露给监控系统需改可达地址
- **`make build:linux` 产物 sqlite 不可用**：构建 `CGO_ENABLED=0`，sqlite 驱动运行期报错（mattn/go-sqlite3 !cgo stub）——sqlite 部署用 CGO=1 构建或切 MySQL（未守护）
- **rate_limit 的 `enabled` 缺省=开、audit 的 `enabled` 缺省=关**：rate_limit `*bool` nil=开（安全默认，显式 `false` 才关）（守护测试：`TestLoginRateLimitMounted`、`TestLoginRateLimitDefaultLimits`、`TestLoginRateLimitDisabled`）；audit 普通 bool 默认关（用户裁定 2026-11-28，显式 `true` 才开），且 **false/缺省启动不建表**（迁移门控随启动态——启用审计需重启）（守护测试：`TestAuditEnabledGate`、`TestMigrateEnabledGate`、`TestAuditMiddlewareDisabled`）；运行期热开而表未建=写失败丢批（不阻塞请求）（未守护）
- **审计容忍丢条**：异步批量落库，缓冲满即丢弃（原子计数、每 256 次告警一条，首条即告警）；落库失败即丢批（逐批 error 日志、无计数），均不反压业务——审计不是强一致账本，强合规项目自行加密落库（守护测试：`TestWriterDropWhenFull`、`TestWriterTickerFlush`、`TestAuditFlushOnRelease`、`TestAuditFlushRespectsCtx`）
- **存量 `failed_jobs` 记录不可按名重放**：修复前落库的 `JobName` 为常量 `crontab.funcJob`（所有 job 包同一适配器），按名无法定位原任务；修复后落库为 registry 真名（只保增量）（守护测试：`TestFailedSaverForBindsJobName`、`TestReplayJobTriggersByName`）
- **cron 锁 TTL 语义**：gomooth/locker v0.2.0 redislock TTL=30s + 看门狗 10s 续期——持有者存活不过期（超长任务安全）、崩溃 ≤30s 释放，无需人工清理崩溃残留锁（未守护）

## 性能提醒

- 数据库连接池 `max_idle=10`、`max_open=100` 为默认值，高负载场景需要调整（未守护）
- 避免 N+1 查询，使用 GORM Preload
- 热点数据用模块 `internal/cache` 层缓存，设置合理过期时间（默认 15 分钟，防止缓存永存）（未守护）
- Job 防并发默认由 crontab 运行器自动加分布式锁（键 `jobTask:{任务名}`，需启用 locker）（守护测试：`TestLockedJobRunsAndReleases`、`TestLockedJobRunsWhenLockerUnavailable`、`TestLockedJobPanicStillReleases`）；仅特殊键语义（跨任务互斥、与命令共键）才在任务体内用 `global.Locker()` 自理（键 `jobTask:{业务域}:{动作}`）
- OpenAPI 限流随端口装配（`internal/server/openapiport` 的 `ipRateLimit()`，IP 50 次/秒；Redis 未启用自动降级直通）保护后端（守护测试：`TestFaceMiddlewarePassthroughWhenRedisDisabled`）

## 扩展点

- **新增数据库连接**：在 `data.persistent.connects` 加配置 → 在 `modules/<模块>/internal/` 下建 model/dao/cache/filter/attr 子目录→ `global.Database().Get("连接名")` 取连接
- **新增缓存/锁引擎**：配置引擎 → 在平台层实现适配器（锁现于 `internal/global/internal/locker`）

## 出站 HTTP 传播

服务间 HTTP 调用应把当前链路注入 `traceparent` 请求头（W3C TraceContext），下游服务即可接续同一链路。入站提取与响应头回写由 HTTP 端口中间件自动完成（见 `docs/configuration.md`「链路追踪」），**出站需业务代码自理**：统一走 `internal/telemetry.InjectTraceHeader(ctx, h)`——当前 ctx 无有效 span 时不注入（no-op），trace 关闭时同理零副作用（守护测试：`TestInjectTraceHeaderNoSpan`、`TestInjectTraceHeaderWithSpan`）。

标准库直用：

```go
req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
if err != nil {
    return err
}
telemetry.InjectTraceHeader(ctx, req.Header)
```

resty 客户端统一接线（钩子对所有请求生效；resty v2 为 `OnBeforeRequest`，v3 同功能钩子为 `OnRequest`）：

```go
client.OnBeforeRequest(func(c *resty.Client, r *resty.Request) error {
    telemetry.InjectTraceHeader(r.Context(), r.Header)
    return nil
})
```
