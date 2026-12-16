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
- access 令牌寿命：`[app].access_token_ttl`（整数秒；未配置或 `<= 0` 取 1800 即 30 分钟；仅无状态形态生效）。登出只吊销刷新凭证，已签发的 access 在到期前仍可通过验签——残留窗口上限即 `[app].access_token_ttl` 加验签宽限（30 秒）（守护测试：`TestLogoutRevokesRefreshButKeepsIssuedAccess`）；启动期首次读取即定形，**改后需重启**、不参与热重载（守护测试：`TestAccessTokenTTLFromConfig`）

## 端口隔离模式

`[server.<port>].isolation`（缺省无需配置：admin/user=`path`、openapi=`domain`；取值仅 `path`/`domain`，非法值启动报错（守护测试：`TestValidate_IsolationIllegalValue`、`TestIsolationPorts`、`TestValidateCoversAllRegisteredPorts`）；**改后需重启**，不参与热重载——路由挂载是启动期动作（未守护））：

- `path`（目录隔离）：同域名部署，URL 带 `/admin` `/user` `/openapi` 端口段，反向代理按首段路由
- `domain`（域名隔离）：每端口独立域名（如 `admin.example.com`），URL 无端口段

URL 形态与切换检查单见 `docs/deployment.md`「端口隔离与 URL 约定」；前缀实现经 `shared/facepath`。

## CORS 跨域白名单

`[server.user].cors` / `[server.admin].cors`（仅 `origins` 一键；openapi 为机器面不走 Setup 链，不涉及）：

- 条目形如 `https://admin.example.com` 或 `https://*.example.com`（单层子域通配，见 `config.OriginMatcher`）（守护测试：`TestOriginMatcher`、`TestOriginMatcherEmpty`）。
- **prod fail-secure**：prod 且 `origins` 未配置 = 拒绝所有跨域请求（启动时 warn 一条）——要放开跨域必须显式配白名单；仅显式的本地/测试环境全放行，环境标识未识别的取值（未配置、拼错）同样按生产形态处理（见「环境变量」）；无 `Origin` 头的请求（非 CORS 请求）不受白名单影响（守护测试：`TestCORSModes`、`TestCORSNonProdAllowsAll`、`TestCORSUnrecognizedEnvRejectsCrossOrigin`、`TestCORSPassesNoOriginRequests`）。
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

## 请求体上限

`[server].max_body_bytes`（协议级请求体上限，三端口共用一个键；用户端/管理端/开放面的基础中间件链各挂一环）：

| 键 | 默认 | 语义 |
|---|---|---|
| `max_body_bytes` | `10485760`（10MiB） | 单个请求体的字节上限；未配置或 `<= 0` 取 10MiB（守护测试：`TestBodyLimitFallsBackToDefaultWhenUnset`、`TestBodyLimitNegativeLimitFallsBackToDefault`）；每次请求读取，**支持热重载**（守护测试：`TestBodyLimitReadsLimitPerRequest`） |

- 超限返回 413，只带状态码、不带响应体（守护测试：`TestBodyLimitRejectsWithBareStatus`），请求不到达处理器（守护测试：`TestBodyLimitRejectsKnownLengthOverLimit`）。
- 超限的 413 与读取出错的 400 落访问日志（访问日志件在上限件之前；拒绝原因经错误链入日志，`http_log_only_error = true` 下同样可见）（守护测试：`TestBodyLimitRejectionLoggedByAccessLog`、`TestBodyLimitRejectionCarriesReason`）。
- 被拒后请求体引用即清空：访问日志不会把超限体读回——已知长度超限底层零读取，长度未知超限只读上限加 1 字节（守护测试：`TestBodyLimitRejectionBodyNotReread`）。
- 判定分两步：`Content-Length` 已知且超限时直接拒绝、不读请求体，JSON/表单/多部分表单一律适用（守护测试：`TestBodyLimitRejectsKnownLengthOverLimit`）；长度未知（chunked）的请求最多读到上限加 1 字节，读满即拒绝（守护测试：`TestBodyLimitUnknownLengthOverLimit`）。
- 未超限的请求放行，处理器读到完整请求体（守护测试：`TestBodyLimitAllowsExactLimit`、`TestBodyLimitUnknownLengthWithinLimit`）；无请求体的请求不受影响（守护测试：`TestBodyLimitSkipsBodylessRequests`）；读取中途出错（如连接断开）返回 400（守护测试：`TestBodyLimitRejectsReadError`）。
- 用户端与管理端启用入参净化的路由（缺省不净化，开启方式见 `docs/notes.md`「入参不做 HTML 净化」）：入参过滤器在链上先于本件，请求体先被它按自有上限读取——JSON/表单 10MiB、多部分表单单段 32MiB，超限返回 400；该上限不随 `max_body_bytes` 变化。缺省（不净化）时过滤器整件跳过，不受影响（未守护）。
- 上限按请求体的字节数计，base64 上传的编码膨胀（约 4/3）计入（未守护）。
- 分块上传每块各受此限；合并后的文件上限另计（见 `docs/notes.md`「分块上传」）（未守护）。

## 端口优雅关停超时

`[server].shutdown_timeout`（端口优雅关停超时，三端口共用一个键；收到停机信号后每个端口等待在途请求排空的预算）：

| 键 | 默认 | 语义 |
|---|---|---|
| `shutdown_timeout` | `10`（秒） | 单端口优雅关停预算（秒）；未配置或 `<= 0` 取 10（守护测试：`TestShutdownTimeoutFallsBackToDefault`）；**构造期定值，不支持热重载**（改后需重启） |

- 预算耗尽仍有未完成请求时 `http.Server.Shutdown` 返回错误，进程以非零退出码结束——对 systemd/k8s 呈现为停机失败。高负载部署（慢请求排空慢）可调大该值。
- 该值须小于全局关停预算（framework 管理器对整个逆序关闭的 30 秒缺省预算）——端口预算不小于全局预算时，端口预算永远等不到到期全局关停已先超时。

## HTTP 缓存

`[server.user].cache` / `[server.admin].cache` / `[server.openapi.cache]`（三端口同构；缺省关、显式开；整段挂载期构造，**改后需重启**）：

| 键 | 默认 | 语义 |
|---|---|---|
| `enabled` | `false` | 缺省关；开启需重启（挂载是启动期动作） |
| `addr` / `auth` / `db` | — | 缓存 Redis 连接（独立于主 `[data.redis]`） |
| `default_ttl` | `300` | 规则未写 `ttl` 时的缓存时长（秒）；`<= 0` 取依赖包默认 5 分钟 |
| `rules.path` | 必填 | 路由模板（gin FullPath）：目录隔离带端口段（`/user/account/users/:id`），域名隔离无端口段（`/account/users/:id`）；精确或 `path + "/"` 前缀命中，多条命中取后配置者——配置顺序即优先级；空或不以 `/` 开头启动报错（守护测试：`TestValidateHTTPCacheRules`） |
| `rules.ttl` | `default_ttl` | 本规则缓存时长（秒）；`<= 0` 取 `default_ttl` |
| `rules.by_user` | `true` | 缺省按用户维度（缓存键含用户）；`false` = 已登录用户间共享；公开规则无效；开放面规则写 `false` 启动报错（恒按应用维度） |
| `rules.skip_query` | 无 | 不计入缓存键的查询参数（`v` 恒不计入） |
| `rules.scope` | 缺省 | 缺省 = 受保护路由；`public` = 公开路由（匿名缓存，仅用户端/管理端；开放面规则写 `public` 启动报错） |

- 配置解析（守护测试：`TestHTTPCacheConfigParse`）。
- 路由规则是**白名单**：不列 = 不缓存；只写 `enabled = true` 而无规则时不挂缓存件、全直通（守护测试：`TestHTTPCacheForGuardMountGate`）。
- 只缓存 GET 的 2xx 响应；缓存键 `httpCache:<端口>:<方法>:<路径>:<查询参数>[:uid=<用户ID>]`——键带端口维度，用户端与管理端互不命中（域名隔离下两端口 URL 路径相同）（守护测试：`TestHTTPCacheForGuardCachesListedRoutesOnly`）。
- 规则匹配与依赖包同语义：精确或 `path + "/"` 前缀，多条命中取后配置者（守护测试：`TestMatchRouteRule`、`TestHTTPCacheForGuardLastMatchingRuleWins`）；`skip_query` 指定的查询参数不计入键（守护测试：`TestHTTPCacheForGuardSkipsConfiguredQueryFields`）。
- 时长取值顺序：规则 `ttl` → `default_ttl` → 依赖包默认（守护测试：`TestHTTPCacheForGuardTTL`）。
- **受保护路由**（规则缺省形态）：缓存件挂在鉴权守卫链尾——未登录 401、无权限 403、跨面令牌都到不了缓存，命中回放不跳过鉴权；用户维度直接取守卫写入的上下文，命中时审计身份已就绪（守护测试：`TestGuardCacheTailAfterAuth`）；令牌刚过期仍在守卫宽限内时照常响应、不再报 500（守护测试：`TestGuardCacheTailExpiredTokenWithinLeeway`）。
- **公开路由**（`scope = "public"`，仅用户端/管理端）：由引擎级的匿名缓存件处理（缓存键不含用户），只对未挂鉴权守卫的路由生效——规则指向受保护路由时不生效，并按路由告警一次（守护测试：`TestHTTPCacheForPublicSkipsProtectedRoutes`、`TestHTTPCacheForPublicWarnsOnceOnMisconfiguredRule`）。安全闸依赖标准守卫链（`UserGuard()`/`AdminGuard()`）首环的标记；自建鉴权链不受此保护，勿将其路径或前缀纳入 `scope = "public"` 规则。
- **开放面**：规则的用户维度即应用维度（取验签通过的应用，恒按应用分键）；不支持 `by_user = false` 或 `scope = "public"`（启动报错）；验签失败、应用停用的请求到不了缓存（守护测试：`TestGuardCacheTailPerApp`、`TestGuardCacheTailStoppedAppCannotHit`）。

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
请求体预读上限 1MB（同响应回放上限）：带幂等键且请求体超过它的请求跳过
幂等保护、直通业务——不论客户端以已知长度还是 chunked 发送：请求体上限件
排在幂等件之前，到幂等件时长度恒为已知值（未守护）；超过
`[server].max_body_bytes` 的请求更早即被 413 拒绝（见「请求体上限」）。
Redis 未启用不挂载；运行期故障放行+告警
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

- 行字段：Port/Method/Route（路由模式，404 回退原始路径）/Status/LatencyMs/IP/UA/身份（guard 注入；登录端点回退 body 的 `account`）/TraceID（trace 关闭时零值）/参数快照（BodyDigest）。探针（`/ping`、`/healthz`、`/readyz`、`/endpoint`）与 `/storage` 静态资源免记（守护测试：`TestAuditMiddlewareRecords`、`TestAuditMiddlewareFormBody`、`TestAuditMiddlewareOversizedBodyNotTruncated`、`TestAuditMiddlewareSkipsFreeRoutes`）。`/endpoint` 是请求回显调试端点，仅在非生产环境挂载（守护测试：`TestEndpointRouteAbsentInProd`、`TestEndpointRouteAbsentForUnrecognizedEnv`）。
- 参数快照脱敏：GET 取 query、其余方法取 body（预读护栏：multipart 豁免退回 query；Content-Length 超 1MB 上限或未知即跳过预读——请求体原样到达 handler、快照退回 query）——body 形态与 CT 声明解耦（`{`/`[` 开头走 JSON 键扫描，其余 k=v 形态走键名脱敏路径，畸形 CT 不绕过键掩码）：敏感键（归一化包含匹配——键名小写、去 `_`/`-` 后含 `password`/`passwd`/`secret`/`token`/`authorization`/`apikey` 任一，或恰为 `key`；驼峰 `oldPassword`、`access_token` 等变体全命中）值掩 `****`，其余值 PII 掩码（手机号留前 3 后 4、身份证留前 4 后 4）；快照 ≤512 字节（守护测试：`TestSanitizeParams`、`TestSanitizeParamsSensitiveKeyVariants`、`TestDigestOfBodyShapeRouting`）。
- 异步批量落库不阻塞请求（缓冲 1024、攒批 64 条或 500ms）——**容忍丢条**：缓冲满即丢弃（原子计数、每 256 次告警一条，首条即告警）；落库失败即丢批（逐批 error 日志、无计数），均不反压业务；强合规项目自行加密落库（守护测试：`TestWriterDropWhenFull`、`TestWriterTickerFlush`）。

## 数据库方言

`[[data.persistent.connects]]` 的 `type` 取 `sqlite`（出厂，开箱即用）、`mysql`（含 `tidb`）或 `postgres`，连接串形态见样例配置的三段示例。模板支持并实测的数据库：SQLite3、MySQL 5.7+、PostgreSQL 14+——三种方言经同一迁移入口建表，表注释、`updated_at` 自动刷新、索引命名由入口按方言处理（守护测试：`TestAutoMigratePostgreSQLTableAndComments`、`TestAutoMigratePostgreSQLUpdatedAtTrigger`、`TestAutoMigrateAddsOnUpdateForMySQL`）。`[data.persistent]` 整段不可热重载。各方言的行为差异（字符串比较大小写、变长列长度校验、自增序列）见 `docs/deployment.md`「数据库方言」。

## 模块私有段

```toml
[modules.account]
db_connect = "platform"   # 模块使用的数据库连接名（默认 platform）
[modules.audit]           # 审计模块同款（audit_logs 表可迁独立库）
db_connect = "platform"
```

段内直接写下的键（含嵌套表；嵌套表须以表头形式声明，如 `[modules.account.xxx]`）进模块的 `Extras`，由模块自行解析。段名无对应模块（拼错或模块未安装）、经隐式中间表写下的嵌套键（如 `[modules.<name>.a.b]`）写了不生效，解析时告警（守护测试：`TestParseConfigWarnsUnknownModuleSections`、`TestParseConfigWarnsUnknownKeys`）。

## 定时任务

| 键 | 默认 | 语义 |
|---|---|---|
| `job.timeout` | `3600`（未配置即取此值） | 单轮任务执行超时（整数秒）；`0` 关闭；任务登记项声明 `Timeout` 时以任务为准。超时轮记入 `failed_jobs`，原因列以「超时：」开头（守护测试：`TestJobTimeoutSavedToFailedJobs`、`TestJobTimeoutPrecedence`）；负数取值启动报错（守护测试：`TestValidateRejectsNegativeJobTimeout`） |

- **本段不支持热重载，改动需重启**：超时在 crontab 启动期读入任务包装链。
- 超时经轮次 ctx 取消传达：任务体须使用传入的 ctx（内部另建 `context.Background()` 的任务不受约束）（守护测试：`TestWrapAppliesTimeoutToRoundCtx`）。

## 消费引擎

`[consumer].engine`：`redis`（默认）/ `kafka` / `httpsqs` / `rabbitmq`——由 queuer 运行器读取，
非法值启动报错不静默空转；引擎名忽略大小写与首尾空白，`[producer].engine` 同口径但留空仍报错（守护测试：`TestStartRejectsUnknownEngine`、`TestBuildUnknownEngine`、`TestNormalizeEngine`、`TestGetProducerNormalizesEngineName`、`TestGetProducerNoEngine`）。

引擎构造经 `internal/server/queuer/engines.go` 注册表（平台唯一 wiring 点）。**所选
引擎的连接地址未配置时启动即报错**（如 engine=redis 而 `[consumer.redis].addr` 为
空——含「未登记任何该引擎消费者」的裸裁剪部署；此前静默跳过的行为已改为显式报错）
（守护测试：`TestGetProducerNoEngine`、`TestGetProducerWithoutAddrs`、`TestRedisEngineWired`、`TestNonRedisEnginesNotWiredByDefault`）。
不用某引擎的裁剪方式见 `docs/mq.md`「装配与裁剪」。

## pprof 调试服务

`[app].pprof_enabled`（默认 false）+ `[app].pprof_addr`（默认 127.0.0.1:6060）：
开启后本机可访问 `/debug/pprof/`（未守护——启动监听行为），含 Go 1.27 的 `goroutineleak`
（永久阻塞 goroutine 检测）等运行期诊断端点（守护测试：`TestPProfEndpoints`）。

## 凭证加密

`[app].encryption_key`：32 字节随机数的 base64（生成：`openssl rand -base64 32`），启用平台级凭证加密（AES-256-GCM）。留空 = 不启用：平台照常启动，保存或使用凭证的接口返回「未配置凭证加密密钥」（`secrets.ErrNotConfigured`）——绝不静默退化为明文落库；留空仅启动期告警（守护测试：`TestValidateWarnsOnEmptyEncryptionKey`）。

- 密文带版本前缀（`enc:v1:`），算法换代时递增（未守护）
- **不支持热重载**（密钥启动期注入 secrets，重载不重新注入——改后须重启）
- **已有加密数据后请勿更换密钥**：换密钥后已保存的凭证无法解密（GCM 认证失败）
- 非法密钥（非 base64、解码后非 32 字节）启动即报错（守护测试：`TestInitRejectsInvalidKey`、`TestInitRejectsNon32ByteKey`）
- 测试进程默认按配置注入（testhelper 步骤 2.1）；依赖「未配置」的用例用 `secrets.ResetForTest()` 显式复位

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

`watch_config_enabled` 的重载是原子整体替换：**可热段**（CORS 白名单、限流/幂等/审计开关、请求体上限、静态资源段——每请求读当前配置的件消费）改后即时生效；**不可热段**（构造期/装配期定型）改后须重启，重载时日志告警「fields requiring restart」列出变更字段（守护测试：`TestConfigReloadEnvChangeWarns`）。新配置段漏登记两表即红（守护测试：`TestHotReloadBoundaryCoversAllSections`）：

- `[app.log]` **整段**（日志级别在 logger 构造期烤进 handler——热改不生效，须重启）
- `app.env`、`app.id`、`app.secret`、`app.session_mode`、`app.access_token_ttl`、`app.idgen_worker_id`、`app.encryption_key`、`app.pprof_*`、`[app.trace]`、`[app.metrics]`、`[app.admin]`
- `server.<port>.addr` / `isolation` / `[server.<port>].session` / `[server.<port>].cache`（整段：连接、时长与规则挂载期构造）/ 限流限额 / 幂等窗口
- `[data.persistent]`、`[data.redis]`、`[data.locker]`、`[data.cache]`（连接构造期）
- `[consumer]` / `[producer]` 的 engine 与各引擎段（运行器接线期）
- `[job]`（任务超时在 crontab 启动期读入任务包装链）

## 多源配置

- **本地文件**：`storage/config/config.toml`
- **远程 URL**：`./main -conf=https://www.domain.com/app/config.toml`
- **自动复制**：`config.toml` 不存在时从 `config.example.toml` 自动复制（守护测试：`TestGetConfigFilenameEmptyCopiesExample`、`TestGetConfigFilenameExplicitMissingNoCopy`）

## 环境变量

### 启动必需项覆盖（环境变量 > 配置文件 > 内置默认）

启动必需项支持经环境变量覆盖（compose / Docker secrets 注入，不依赖配置中心）。覆盖变量形如 `<前缀>_<后缀>`：前缀经 `QST_ENV_PREFIX` 指定（去首尾空白，缺省 `QST`）——克隆项目可保留自有品牌的变量名（如 `DEPLOYX_SECRET`），同机多实例也不互扰。解析与热重载同入口生效，覆盖先于校验（校验看到的是最终值）。

| 后缀 | 覆盖目标 | 校验 |
|---|---|---|
| `APP_ENV` | `[app].env` | — |
| `SECRET` | `[app].secret` | — |
| `ADMIN_ACCOUNT` / `ADMIN_PASSWORD` | `[app.admin]` 初始账号/密码 | — |
| `IDGEN_WORKER_ID` | `[app].idgen_worker_id` | 0–1023，越界启动报错 |
| `ENCRYPTION_KEY` | `[app].encryption_key` | — |
| `DB_DRIVER` / `DB_DSN` | platform 连接的 type / dsn | 连接不存在且有 DSN 时按内置默认追加（缺省 type=mysql）；只给 driver 不追加 |
| `REDIS_ADDR` / `REDIS_PASSWORD` / `REDIS_DB` | 五处 redis 段（`[data.redis]`、`[data.locker.redis]`、`[data.cache.redis]`、`[consumer.redis]`、`[producer.redis]`） | 库号 ≥0，越界启动报错 |

- **Docker secrets 约定**：任一覆盖变量值为 `file:<路径>` 时读取文件内容并去首尾空白；文件缺失或内容为空均启动报错，不静默成空串（守护测试：`TestResolveSecretFileMissing`、`TestResolveSecretRejectsEmptyFile`、`TestApplyEnvOverridesReadsSecretFile`、`TestApplyEnvOverridesSecretFileMissingErrors`）
- **非空才覆盖**：未设置、空串或纯空白等价于「不覆盖」（守护测试：`TestApplyEnvOverridesEmptyDoesNotOverride`、`TestApplyEnvOverridesBlankDoesNotOverride`、`TestParseConfigAppliesEnv`、`TestParseConfigAppliesEnvBeforeValidate`）

### 测试与约定变量

```bash
export TEST_CONFIG_PATH=/path/to/config.toml   # 仅测试进程生效（testhelper 配置发现优先级之一）
```

环境标识（`global.Env()` 的 prod/local/test 判定，驱动 CORS fail-secure、出厂密钥拦截、调试开关、`/endpoint` 挂载等）读 `[app].env` 配置值（可经 `<前缀>_APP_ENV` 覆盖）。合法取值（大小写不敏感）：`prod`/`production`=生产、`local`/`localhost`=本地、`test`/`qa`=测试；**只有显式的本地与测试才是非生产**，其余取值（未配置、拼错如 `dev`/`staging`）一律按生产形态处理并在解析时告警，出厂密钥未更换则启动报错（守护测试：`TestEnvClassifies`、`TestValidate_UnrecognizedEnvWarns`、`TestValidate_DefaultSecretRejectedInProd`）。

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

未识别的键（结构体没有对应字段的键——拼错的键、已退役的键与段）不生效，解析时告警并列出键名，只告警不报错：存量配置带退役键不会导致启动失败。`[modules.<name>]` 段内直接写下的键属模块私有配置通道，不在告警之列；段名无对应模块、经隐式中间表写下的嵌套键同样告警（守护测试：`TestParseConfigWarnsUnknownKeys`、`TestParseConfigWarnsUnknownModuleSections`）。环境标识未识别、链路采样率未配的告警同走此通道。启动与热重载都经同一解析入口：启动期告警在日志初始化之后输出到应用日志（配置解析先于日志初始化，直接输出只到标准错误流、进不了文件日志），热重载同路径（守护测试：`TestReloadConfigEmitsWarnings`、`TestServerLifecycleConfigWarningsInAppLog`）。
