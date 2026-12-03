# 注意事项

> 通用组件访问方式与禁用行为见 `docs/architecture.md`「全局组件访问」；健康检查端点见 `docs/deployment.md`。本文仅列项目特有的陷阱与警告。

## 安全警告

- **JWT 密钥**：`app.secret` 必须改为强随机字符串，不要用默认值 `go-quick-server-template`
- **示例文件**：生产环境设置 `app.clear_example_file=true` 清理示例代码（未守护）
- **角色名称**：超级管理员角色为 `RoleSuper`（非 RoleAdmin）（守护测试：`TestAdminGuardFlow`）
- **OpenAPI 三方应用缓存**：`open_apps` 表直改（禁用/换钥）后跑 `./main -mode=cmd -cmd.name=openapp:reload` 清缓存即刻生效（TTL 1h 内的旧数据窗口）；**OpenAPI 签名**：`appSecret` 存于 `open_apps` 表不可泄露；`sign-debugger` AppID 仅用于调试，生产环境确保不存在此记录；签名算法不加密传输内容，生产必须走 HTTPS（守护测试：`TestGuardChainShape`、`TestOpenAPPFirstByAppID`）；`Nonce` 必填+验签后查重已封 5 分钟时间窗内原样重放（守护测试：`TestAuthNonceReplayRejected`）——Redis 故障窗内保护归零（fail-open）

## 常见陷阱

- **Cache 禁用但代码使用**：DAO/Service 调用 `global.StringCacheManager()` 前未检查错误，导致运行时 panic（守护测试：`TestAccessorsDisabledReturnError`）
- **stateful 会话需 Redis**：`session_mode=stateful` 而 Redis 未启用时，登录/刷新/验签链返回明确错误（错误码 11011，指引启用 `[data.redis]` 后重启），无内存降级（守护测试：`TestStatefulStoresRedisDisabled`）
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
- OpenAPI 限流随端口装配（`internal/server/openapiport` 的 `ipRateLimit()`，IP 50 次/秒；Redis 未启用自动降级直通，运行期故障 fail-open 放行）保护后端（守护测试：`TestFaceMiddlewarePassthroughWhenRedisDisabled`、`TestIPRateLimitStoreErrFailOpen`）
- **idgen 多实例部署须各配不同 `[app].idgen_worker_id`**：同 ID 双实例序列独立必撞 ID（越界启动报错有守护，同值多实例无运行期检测——部署纪律，未守护）

## 扩展点

- **新增数据库连接**：在 `data.persistent.connects` 加配置 → 在 `modules/<模块>/internal/` 下建 model/dao/cache/filter/attr 子目录→ `global.Database().Get("连接名")` 取连接
- **新增缓存/锁引擎**：配置引擎 → 在平台层实现适配器（锁现于 `internal/global/internal/locker`）

## panic 日志采集与错误感知

服务各运行形态发生 panic 时的留痕与自愈行为（含堆栈、可经 `trace_id` 关联链路，均落 `storage/logs/<形态>/` 文件日志）：

| 场景 | 进程 | 行为 |
|---|---|---|
| HTTP handler panic（三端口） | 存活，返回 500 | `httpserver.Recovery` 落 Error 日志（method/path/ip/panic/stack/trace_id）；断连（EPIPE/ECONNRESET）与哨兵（`http.ErrAbortHandler`）降级 Warn 短行不打堆栈 |
| 定时任务 panic | 存活 | 日志带堆栈与轮次 trace_id，span 标记 Error；指标 `job.run.total{result=panic}` 计数 |
| MQ 消费 handler panic（redis/httpsqs） | 存活 | 消息级日志（trace_id+堆栈）+ 消费循环退避自愈重启（指数退避封顶 30s、停机不重启），消息不确认留待重投 |
| MQ 消费 handler panic（kafka） | 存活 | 消息级就地消化（不提交、分区重投），重试 worker 同自愈；退避压毒消息回流频率 |
| MQ 消费 handler panic（rabbit） | 存活 | 消息级消化 + `Nack(requeue=true)` 重回队列，循环继续；停机窗口不确认不拒绝（unacked 由 broker 断连重投） |
| 一次性命令 panic | 受控退出 | 转失败上抛（非零退出码）+ 日志带堆栈 |
| 启动期 panic（配置加载后） | 受控退出 | 尽量落一条文件日志后非零退出 |

注意事项：

- **HTTP panic 的 trace_id 为显式提取**：panic 展开时 span 已结束，框架 logger 的自动注入（门为 span 是否在录）不再生效，`Recovery` 内直取 SpanContext 拼入日志属性——两种机制并存是结构使然，非冗余。
- **毒消息（poison message）风险**：同一条消息因自身内容反复触发 panic 时，kafka/rabbit 会持续重投。现有缓解为消息级退避（约 1s）+ panic 日志限频（每 256 条报一条），根因死信化（计数超阈送失败落库/死信）未实现；发现单消息循环 panic 时应人工介入。
- **panic 请求的访问日志与指标缺口**：`HttpLogger`/`Metrics` 中间件在 panic 展开时跳过（无 defer），该请求无访问日志行、无 `http.server.requests` 打点——Recovery 日志已含 method/path，感知不缺角；如需补齐另行评估。
- **业务自建 goroutine** 的 panic 不在任何恢复层内，会直接终止进程（stderr + 非零退出）。需要自愈时参照 MQ 引擎的自愈 goroutine 模式（`gomooth/mq/engine` 的 `GoRestart`）。
- 配置加载（`InitLogger`）之前的启动 panic 结构上无法落文件日志，仅 stderr——部署侧兜底建议见 `docs/deployment.md`「日志采集兜底」。

## 出站 HTTP 调用

**统一走 `xclient`（`github.com/gomooth/pkg/http/xclient`，resty 预接线工厂）**：W3C traceparent 链路注入、出站指标（`http.client.requests`：方法/主机/状态码）、错误路径日志内置；超时缺省 10s、重试/BaseURL/固定头可配；三方证书非正式场景有 TLS 选项（`WithTLSInsecureSkipVerify` 跳过校验——中间人风险自担；`WithTLSRootCAs(pool)`+`LoadCertPool(pem...)` 自定义受信 CA，校验保持开启，优先用后者）。入站提取与响应头回写由 HTTP 端口中间件自动完成（见 `docs/configuration.md`「链路追踪」）：

```go
client := xclient.New()                                  // 基础形态
client := xclient.New(xclient.WithTimeout(5 * time.Second),
    xclient.WithRetry(3, 100*time.Millisecond, 2*time.Second,
        func(r *resty.Response, err error) bool { return err != nil || r.StatusCode() >= 500 }),
)                                                        // 超时与重试
resp, err := client.R().SetContext(ctx).Get(url)         // 携链路 ctx 即自动注入
```

标准库直用（无 xclient 的场景）仍走 `internal/telemetry.InjectTraceHeader(ctx, h)`——当前 ctx 无有效 span 时不注入（no-op）（守护测试：`TestInjectTraceHeaderNoSpan`、`TestInjectTraceHeaderWithSpan`）：

```go
req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
if err != nil {
    return err
}
telemetry.InjectTraceHeader(ctx, req.Header)
```

**Redis 运行期故障的降级口径**（登录限流/开放面 nonce 查重/幂等键统一）：放行+告警（fail-open）——Redis 是可选组件、上述均为软保护，不连坐可用性；故障窗内对应保护归零，恢复即自愈。

## 错误码新旧映射（号段归一迁移参考）

通用语义码与框架域码已迁入 5 位 10 段（10000-10999）族平台段；前端按
下表对码即可。**窗口期纪律**：只升依赖不重生成树的项目，模板内的
example 模块码（10001 → 14001）须同步迁移或删除——新平台码 10001 与
老 example 10001 数值同段重叠，不处理会出现同码双义。

| 符号 | 旧码 | 新码 | 归属 |
|---|---|---|---|
| ErrorBadRequest 等 3xxx 十码 | 3001-3010 | 10001-10010 | `shared/ecode` |
| ErrorAuthParams 等 4xxx 五码 | 4000-4004 | 10100-10104 | `shared/ecode` |
| ErrJWTSecretNotSet | 11001 | 10201 | pkg `http/jwt` |
| ErrJWTTokenInvalid | 11002 | 10202 | pkg `http/jwt` |
| ErrJWTTokenExpired | 11003 | 10203 | pkg `http/jwt` |
| ErrJWTTokenRevoked | 11004 | 10204 | pkg `http/jwt` |
| ErrMQPublish | 14001 | 10301 | mq 本体 |
| ErrMQConsume | 14002 | 10302 | mq 本体 |
| ErrCacheMiss | 13001 | 10401 | framework `cache` |
| ErrCacheReadFailed | 13003 | 10402 | framework `cache` |
| ErrCacheNotInitialized | 13004 | 10403 | framework `cache` |
| ErrDBConnect → DBConnectFailed | 12001 | 1007 | xerror 上游 DB 族 |
| ErrStoragePathInvalid | 15001 | 10501 | pkg `storage` |
| ExampleInternalError | 10001 | 14001 | example 模块 |
| SessionRedisDisabled | 4001 | 11011 | account `internal/ecode`（原定义在 helper 包） |

集中定义包（framework/xcode）已随迁移退役；account 会话依赖码 4001 补
迁 11011；其余 8 个无消费码（10000/10005/13002/14003/15002/
16001-16003）直接消亡，无映射。

## 会话与幂等的两处既定取舍

- **refresh token 重放即族吊销（严格形）**：网络重试双发同一 refresh token 时，第二次到达即判重放——吊销该用户整族 refresh 凭证、强制重登。这是有意的安全侧取向（重放=可能的窃取信号，宁误伤不放过）；依赖「客户端重试恒用上一次成功响应的新凭证」的调用方不受影响。
- **开放面幂等键挂载期定形**：`[server.openapi].idempotency` 的 Redis 依赖在端口装配期探测——挂载时 Redis 未启用则该幂等件整窗不挂载（无运行期恢复）；`enabled` 每请求读（热关即直通）。重启后恢复。
