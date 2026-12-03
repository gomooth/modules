# 配置说明

配置字段清单及注释见 `storage/config/config.example.toml`；`config.toml` 不存在时启动会自动复制一份自 example（`-conf` 走缺省流程时）（守护测试：`TestGetConfigFilenameEmptyCopiesExample`、`TestGetConfigFilenameExplicitMissingNoCopy`、`TestGetConfigFilenameFastPathNoSideEffect`）。本文只记录 toml 表达不出的行为特性。

## 端口与形态

| 段 | 端口 | 鉴权 | 说明 |
|----|------|------|------|
| `[server.user]` | :8000 | JWT + 角色 | 用户端（登录用户） |
| `[server.admin]` | :8001 | JWT + 角色（独立） | 管理端；`[server.admin].session.db` 默认 11 |
| `[server.openapi]` | :8002 | AppID + 签名 | 三方开放面 |

- 用户端/管理端为独立引擎：各自 addr/host/cache/session，可分进程部署（`-mode=user|admin`）（未守护）。
- 会话键空间按端口隔离（Redis DB user=10/admin=11）：同一用户两端登录互不顶号、注销不连坐（守护测试：`TestSessionStorePortIsolation`、`TestServerPortSplit`）。

## 端口隔离模式

`[server.<port>].isolation`（缺省无需配置：admin/user=`path`、openapi=`domain`；取值仅 `path`/`domain`，非法值启动报错（守护测试：`TestValidate_IsolationIllegalValue`、`TestIsolationPorts`、`TestValidateCoversAllRegisteredPorts`）；**改后需重启**，不参与热重载——路由挂载是启动期动作（未守护））：

- `path`（目录隔离）：同域名部署，URL 带 `/admin` `/user` `/openapi` 端口段，反向代理按首段路由
- `domain`（域名隔离）：每端口独立域名（如 `admin.example.com`），URL 无端口段

URL 形态与切换检查单见 `docs/deployment.md`「端口隔离与 URL 约定」；前缀实现经 `shared/facepath`。

## CORS 跨域白名单

`[server.user].cors` / `[server.admin].cors`（仅 `origins` 一键；openapi 为机器面不走 Setup 链，不涉及）：

- 条目形如 `https://admin.example.com` 或 `https://*.example.com`（单层子域通配，见 `config.OriginMatcher`）（守护测试：`TestOriginMatcher`、`TestOriginMatcherEmpty`）。
- **prod fail-secure**：prod 且 `origins` 未配置 = 拒绝所有跨域请求（启动时 warn 一条）——要放开跨域必须显式配白名单；非 prod 环境全放行；无 `Origin` 头的请求（非 CORS 请求）不受白名单影响（守护测试：`TestCORSModes`、`TestCORSNonProdAllowsAll`、`TestCORSPassesNoOriginRequests`）。
- 白名单每请求读当前配置——**支持热重载**（未守护）。

## 登录限流

`[server.user].rate_limit` / `[server.admin].rate_limit`（登录防爆破两级限流，挂登录公开组）：

| 键 | 默认 | 语义 |
|---|---|---|
| `enabled` | `true` | `*bool`：缺省=开（安全默认），显式 `false` 才关（守护测试：`TestLoginRateLimitMounted`、`TestLoginRateLimitDisabled`）；每请求读取，开关热更生效（未守护） |
| `ip_per_minute` | `10` | IP 维度每分钟限额（<=0 取默认） |
| `account_per_minute` | `5` | IP+账号维度每分钟限额（<=0 取默认） |

- 两级限流：IP 级总量兜底 + 账号级精限（默认 10/5，见键表）；body 无 `account` 字段/解析失败回退纯 IP 键（fail-safe，缺字段不构成限流旁路）（守护测试：`TestLoginRateLimitFallbackToIP`、`TestLoginRateLimitBoundary`）。
- 双 store：Redis 启用 → 多实例共享精确计数（键前缀分端口隔离）（守护测试：`TestLoginRateLimitSharedAcrossInstances`、`TestLoginRateLimitRedisPortIsolation`）；未启用 → 内存令牌桶（ulule）单实例计数，clone 开箱零依赖。Redis 运行期故障 → 放行+告警（fail-open：限流为软保护，不连坐登录可用性，守护测试：`TestLoginRateLimitStoreErrFailOpen`）。
- 超限响应 429：`{"error","retry_after"}` + `X-RateLimit-*` 头（守护测试：`TestLoginRateLimitDefaultLimits`）。
- 限额为挂载期定值（limiter 随实例构造）——**改限额需重启**；仅 `enabled` 开关热更生效（未守护）。

## 开放面签名与重放防护

开放面签名规范串自本版本起新增 `nonce` 必填参数（**破坏性变更**）：请求头
`Nonce` 必填、参与规范串字典排序拼接，验签通过后查重（Redis `SET NX`，
键 `openapi:nonce:{appId}:{nonce}`，TTL 11 分钟=2×±5min 窗+余量）——同一
签名请求在时间窗内原样重放将被拒绝（401，码 11013）；缺 `Nonce` 请求
401，码 11012。**存量签名调用方须同步改造**（规范串加入 nonce 后签名输出
变化）。`apiVersion`/`signType` 不变。

- Redis 未启用：退进程内 seen-set（单实例窗口内仍防重放）
- Redis 运行期故障：放行+告警（fail-open；故障窗内重放保护归零）
- 轻链（无签名端点）不使用 nonce；`Header.Validate` 不校验本字段

## 开放面幂等键

`[server.openapi].idempotency`（三方重复投递/网络重试防护；面级件，仅
POST/PUT/DELETE 生效，请求带 `Idempotency-Key` 头即参与）：

| 键 | 默认 | 语义 |
|---|---|---|
| `enabled` | `false` | 显式开；每请求读取，开关热更生效 |
| `window_seconds` | `86400` | 判重窗口（秒）；挂载期定值，改后需重启 |

行为：同键同指纹（method+path+query+body 的 SHA-256，查询串属请求内容）
窗口内**回放首个响应**；同键异指纹 409（码 10601）；同键在途 409
（码 10602，在途键 30 秒完成即删——业务 handler 超时需显式调大；
码 10603 为响应超限不可回放）。401 与瞬时 5xx（500/502/503/504）不入
缓存——鉴权失败与瞬时故障不锁死同键重试。幂等键须由调用方随机生成（UUID 级熵——键可猜则防护失效）。
请求体预读上限 1MB（同响应回放上限）：已知长度超限跳过幂等直通；未知
长度（chunked）读到上限 413。Redis 未启用不挂载；运行期故障放行+告警
（fail-open：故障窗内重复副作用可能发生，重试节奏由调用方自担）。

## 分布式 ID 生成器

`[app].idgen_worker_id`（雪花算法 64 位：41bit 毫秒｜10bit 机器｜12bit
序列）：单进程形态缺省 `0` 合法；**多实例部署必须各配不同值**（同 ID 双
实例序列独立必撞 ID）；越界（<0 或 >1023）启动报错。时钟回拨自动借上次
时间戳续发（单调不阻塞，告警一条）。

## 管理端操作审计

`[server.admin].audit`（admin 端口操作审计；查询面 `GET /admin/audit/audits`，经管理端鉴权、启动态门控——`enabled=false` 时查询面不注册（守护测试：`TestAuditEnabledGate`））：

| 键 | 默认 | 语义 |
|---|---|---|
| `enabled` | `false` | 默认关（用户裁定 2026-11-28），显式 `enabled = true` 才开（守护测试：`TestAuditMiddlewareDisabled`）；每请求读取，开关热更生效（未守护） |

- **迁移门控**：`audit_logs` 表所有权归 audit 模块（`modules/audit/migrate.go`，连接名经 `[modules.audit].db_connect` 缺省 platform）——启动时 `enabled=false`/未配置即不执行 AutoMigrate（全新库不建表）；**启用审计需重启**（迁移与查询面随启动态）（守护测试：`TestMigrateEnabledGate`）。运行期热开 `enabled` 而表未建 → 写入失败走逐批 error 日志丢批路径（不 panic 不阻塞请求）（未守护）。

- 行字段：Port/Method/Route（路由模式，404 回退原始路径）/Status/LatencyMs/IP/UA/身份（guard 注入；登录端点回退 body 的 `account`）/TraceID（trace 关闭时零值）/参数快照（BodyDigest）。探针（`/ping`、`/healthz`、`/readyz`、`/endpoint`）与 `/storage` 静态资源免记（守护测试：`TestAuditMiddlewareRecords`、`TestAuditMiddlewareFormBody`、`TestAuditMiddlewareOversizedBodyNotTruncated`、`TestAuditMiddlewareSkipsFreeRoutes`）。
- 参数快照脱敏：GET 取 query、其余方法取 body（预读护栏：multipart 豁免退回 query；Content-Length 超 1MB 上限或未知即跳过预读——请求体原样到达 handler、快照退回 query）——body 形态与 CT 声明解耦（`{`/`[` 开头走 JSON 键扫描，其余 k=v 形态走键名脱敏路径，畸形 CT 不绕过键掩码）：敏感键（归一化包含匹配——键名小写、去 `_`/`-` 后含 `password`/`passwd`/`secret`/`token`/`authorization`/`apikey` 任一，或恰为 `key`；驼峰 `oldPassword`、`access_token` 等变体全命中）值掩 `****`，其余值 PII 掩码（手机号留前 3 后 4、身份证留前 4 后 4）；快照 ≤512 字节（守护测试：`TestSanitizeParams`、`TestSanitizeParamsSensitiveKeyVariants`、`TestDigestOfBodyShapeRouting`）。
- 异步批量落库不阻塞请求（缓冲 1024、攒批 64 条或 500ms）——**容忍丢条**：缓冲满即丢弃（原子计数、每 256 次告警一条，首条即告警）；落库失败即丢批（逐批 error 日志、无计数），均不反压业务；强合规项目自行加密落库（守护测试：`TestWriterDropWhenFull`、`TestWriterTickerFlush`）。

## 模块私有段

```toml
[modules.account]
db_connect = "platform"   # 模块使用的数据库连接名（默认 platform）
[modules.audit]           # 审计模块同款（audit_logs 表可迁独立库）
db_connect = "platform"
```

## 消费引擎

`[consumer].engine`：`redis`（默认）/ `kafka` / `httpsqs` / `rabbitmq`——由 queuer 运行器读取，
非法值启动报错不静默空转（守护测试：`TestStartRejectsUnknownEngine`、`TestBuildUnknownEngine`）。

引擎构造经 `internal/server/queuer/engines.go` 注册表（平台唯一 wiring 点）。**所选
引擎的连接地址未配置时启动即报错**（如 engine=redis 而 `[consumer.redis].addr` 为
空——含「未登记任何该引擎消费者」的裸裁剪部署；此前静默跳过的行为已改为显式报错）
（守护测试：`TestGetProducerNoEngine`、`TestGetProducerWithoutAddrs`、`TestRedisEngineWired`、`TestNonRedisEnginesNotWiredByDefault`）。
不用某引擎的克隆者裁剪方式见 `docs/mq.md`「装配与裁剪」。

## pprof 调试服务

`[app].pprof_enabled`（默认 false）+ `[app].pprof_addr`（默认 127.0.0.1:6060）：
开启后本机可访问 `/debug/pprof/`（未守护——启动监听行为），含 Go 1.27 的 `goroutineleak`
（永久阻塞 goroutine 检测）等运行期诊断端点（守护测试：`TestPProfEndpoints`）。

## 链路追踪

`[app.trace]`（装配见 `internal/telemetry`；字段注释另见 `config.example.toml`）：

| 键 | 默认 | 语义 |
|---|---|---|
| `enabled` | `false` | 总开关：关闭 = 全局 noop（provider/propagator），零开销（守护测试：`TestInitDisabledNoopProvider`） |
| `otlp_endpoint` | `""` | OTLP collector 地址（`host:port`，`http://`/`https://` 前缀自动剥离）；`http://`（或无前缀）走明文（TLS 终结交由反代/collector 前置），`https://` 走 TLS（自签证书需系统信任或反代终结）；**空 = 不上报**，span 仍 recording，`trace_id`/`span_id` 仅进本地日志关联（守护测试：`TestInitEnabledNoEndpointRecordingSpan`、`TestInitHttpsEndpointAccepted`） |
| `sample_ratio` | 缺省 `0.0`（= 全丢弃），手写段必须显式设置；推荐 `1.0` | 采样率 0.0~1.0（越界收敛：0=全丢弃、1=全采样）；采样器为 `ParentBased + TraceIDRatioBased`——带远端父链的请求跟随父决策，本地根按比例（守护测试：`TestInitSampleRatioZeroDropsAll`） |
| `db_span` | `false` | GORM SQL span（`db <op>`，属性含 db.system/rows/elapsed）（守护测试：`TestInitDBInjectsGormPluginWhenDbSpan`） |
| `redis_span` | `false` | go-redis 命令 span（`redis <cmd>`）（守护测试：`TestCacheAndLockerProduceRedisSpan`） |

> **注意**：`[app.trace]` 段为手写新增时（存量部署升级场景），`sample_ratio` 缺省取 Go 零值 `0.0` 即全采样丢弃——`enabled=true` 后日志仍无 `trace_id` 多属此因，需显式配置 `sample_ratio=1.0`（守护测试：`TestInitSampleRatioZeroDropsAll`）。`config.example.toml` 已显式写 `1.0`，照抄示例段则无此陷阱。

- **本段不支持热重载，改动需重启**：TracerProvider 采样器在装配期固化、运行期不可切换（enabled/采样率/endpoint 的增改都走重启）；`watch_config_enabled` 的整体替换对 trace 段无效（与 DB/Redis 连接同一口径，见「三个清理/监听开关的交互」）（未守护）。
- 采样决策独立于上报：`otlp_endpoint` 为空时 span 照常 recording 并进日志/传播，仅不上报——本地关联（日志按 trace_id 聚合）不依赖 collector（守护测试：`TestInitEnabledNoEndpointRecordingSpan`）。
- 开启后：HTTP 端口入站提取 `traceparent`、响应头回写供调用方/网关串联；链内 `slog.*Context` 日志自动带 `trace_id`/`span_id`；MQ 生产按引擎口径传播（口径与陷阱见 `docs/notes.md`）；OTLP 不可达不阻塞启动（见 `docs/notes.md`）（守护测试：`TestTraceContextExtractsParentHeader`、`TestTraceContextGarbageHeaderStartsNewRoot`、`TestTraceEndToEndHttpRequestLogCarriesIDs`、`TestTraceDisabledLogHasNoTraceFields`、`TestInitUnreachableEndpointStillSucceeds`）。

## 指标

`[app.metrics]`（装配见 `internal/telemetry`；字段注释另见 `config.example.toml`）：

| 键 | 默认 | 语义 |
|---|---|---|
| `enabled` | `false` | 总开关：关闭 = 维持 noop，零开销（守护测试：`TestMetricsDisabledKeepsNoop`、`TestMetricsPassThrough`） |
| `otlp_endpoint` | `""` | OTLP collector 地址（`http://`/`https://` 前缀自动剥离，语义同 `[app.trace]`）；**空 = 不上报**；非空走周期导出（默认 60s 间隔，Shutdown 终末 flush）（守护测试：`TestMetricsOTLPOnlyBuildsWithoutProm`） |
| `prom_addr` | `""`（未配置即空） | Prometheus 出口地址——**留空 = 不开启**（并非默认监听 6061）；`enabled=true` 且非空才监听，`/metrics` 渲染；示例值 `127.0.0.1:6061` 仅本机可达（守护测试：`TestMetricsPromBuildsProvider`） |

- 双出口独立门控：OTLP 看 `otlp_endpoint` 非空、Prometheus 看 `prom_addr` 非空（总开关 `enabled=false` 时两者皆无）（守护测试：`TestMetricsPromBuildsProvider`、`TestMetricsOTLPOnlyBuildsWithoutProm`、`TestMetricsDisabledKeepsNoop`）。
- **本段不支持热重载，改动需重启**：MeterProvider 装配期固化（与 `[app.trace]` 同口径）（未守护）。
- 指标族并存：平台打点（HTTP `http.server.requests`/`http.server.request.duration`，route 标签按路由模板取值（守护测试：`TestMetricsRouteLabel`））与外部仓打点（`job.run.total{job_name,result}`（pkg，result 值域 success/error/panic）、`job.run.duration`/`job.run.retry`（pkg）、`<prefix>.consumer.messages{topic,group,outcome}` / `<prefix>.consumer.retries` / `<prefix>.consumer.dead_letters`（mq 仓，prefix=引擎名））经同一 otel 全局 MeterProvider 导出——Prometheus `/metrics` 同时渲染各族，OTLP 同理齐报（未守护——外部仓打点族与同渲染语义归驱动仓域）。

## 热重载边界

`watch_config_enabled` 的重载是原子整体替换：**可热段**（CORS 白名单、限流/幂等/审计开关、静态资源段——每请求读当前配置的件消费）改后即时生效；**不可热段**（构造期/装配期定型）改后须重启，重载时日志告警「fields requiring restart」列出变更字段（守护测试：`TestConfigReloadEnvChangeWarns`）。新配置段漏登记两表即红（守护测试：`TestHotReloadBoundaryCoversAllSections`）：

- `[app.log]` **整段**（日志级别在 logger 构造期烤进 handler——热改不生效，须重启）
- `app.env`、`app.id`、`app.secret`、`app.session_mode`、`app.idgen_worker_id`、`app.pprof_*`、`[app.trace]`、`[app.metrics]`、`[app.admin]`
- `server.<port>.addr` / `isolation` / `[server.<port>].session` / `[server.<port>].cache`（连接挂载期构造）/ 限流限额 / 幂等窗口
- `[data.persistent]`、`[data.redis]`、`[data.locker]`、`[data.cache]`（连接构造期）
- `[consumer]` / `[producer]` 的 engine 与各引擎段（运行器接线期）

## 多源配置

- **本地文件**：`storage/config/config.toml`
- **远程 URL**：`./main -conf=https://www.domain.com/app/config.toml`
- **自动复制**：`config.toml` 不存在时从 `config.example.toml` 自动复制（守护测试：`TestGetConfigFilenameEmptyCopiesExample`、`TestGetConfigFilenameExplicitMissingNoCopy`）

## 环境变量

配置以文件为权威，**没有「环境变量 > 配置文件 > 默认值」的通用覆盖机制**（未守护）——仅测试基建认识一个约定变量：

```bash
export TEST_CONFIG_PATH=/path/to/config.toml   # 仅测试进程生效（testhelper 配置发现优先级之一）
```

环境标识（`global.Env()` 的 prod/local/test 判定，驱动 CORS fail-secure 等安全缺省）读 `[app].env` 配置值，不读 `APP_ENV` 环境变量（守护测试：`TestEnvClassifies`）。

## 三个清理/监听开关的交互

| 开关 | 作用 | 交互 |
|------|------|------|
| `app.clear_example_file` | 删除 `config.example.toml` | 独立生效（未守护） |
| `app.clear_config_file` | 删除 `config.toml` | 若同时开启 `watch_config_enabled` 则跳过删除（未守护） |
| `app.watch_config_enabled` | 监听配置**目录**（原子保存换 inode 不失效），热重载 | 热重载为原子整体替换（`config.Swap`）（守护测试：`TestSwapAtomicity`、`TestConcurrentSwapAndRead`、`TestFileServerWatchAfterRemoveRecreate`、`TestFileServerWatchAfterRenameReplace`）；DB/Redis 连接等仍需重启（未守护） |

## 配置验证

```bash
./main -conf=config.toml -mode=user
```
