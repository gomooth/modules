# 配置说明

配置字段清单及注释见 `storage/config/config.example.toml`；`config.toml` 不存在时启动报错并指明起步操作（`-conf` 走缺省流程时）（守护测试：`TestGetConfigFilenameEmptyMissingFailsLoud`、`TestGetConfigFilenameExplicitMissingNoCopy`、`TestGetConfigFilenameFastPathNoSideEffect`）。本文只记录 toml 表达不出的行为特性。

## 端口与形态

| 段 | 端口 | 鉴权 | 说明 |
|----|------|------|------|
| `[server.user]` | :8000 | JWT + 角色 | 用户端（登录用户） |
| `[server.admin]` | :8001 | JWT + 角色（独立） | 管理端；`[server.admin].session.db` 默认 11 |
| `[server.openapi]` | :8002 | AppID + 签名 | 三方开放面 |

- 用户端/管理端为独立引擎：各自 addr/host/cache/session，可分进程部署（`-mode=user|admin`）（未守护）。
- 会话键空间按端口隔离（Redis DB user=10/admin=11）：同一用户两端登录互不顶号、注销不连坐（守护测试：`TestSessionStorePortIsolation`、`TestServerPortSplit`）。
- access 令牌寿命：`[app].access_token_ttl`（整数秒；未配置（0）取 1800 即 30 分钟，负数启动报错；仅无状态形态生效）。登出只吊销刷新凭证，已签发的 access 在到期前仍可通过验签——残留窗口上限即 `[app].access_token_ttl` 加验签宽限（30 秒）（守护测试：`TestLogoutRevokesRefreshButKeepsIssuedAccess`）；启动期首次读取即定形，**改后需重启**、不参与热重载（守护测试：`TestAccessTokenTTLFromConfig`）

## 端口隔离模式

`[server.<port>].isolation`（缺省无需配置：admin/user=`path`、openapi=`domain`；取值仅 `path`/`domain`，非法值启动报错（守护测试：`TestValidate_IsolationIllegalValue`、`TestIsolationPorts`、`TestValidateCoversAllRegisteredPorts`）；**改后需重启**，不参与热重载——路由挂载是启动期动作（未守护））：

- `path`（目录隔离）：同域名部署，URL 带 `/admin` `/user` `/openapi` 端口段，反向代理按首段路由
- `domain`（域名隔离）：每端口独立域名（如 `admin.example.com`），URL 无端口段

URL 形态与切换检查单见 `docs/deployment.md`「端口隔离与 URL 约定」；前缀实现经 `shared/facepath`。

## CORS 跨域白名单

`[server.user].cors` / `[server.admin].cors`（仅 `origins` 一键；openapi 为机器面不走 Setup 链，不涉及）：

- 条目形如 `https://admin.example.com` 或 `https://*.example.com`（单层子域通配，见 `config.OriginMatcher`）（守护测试：`TestOriginMatcher`、`TestOriginMatcherEmpty`）。
- **prod fail-secure**：prod 且 `origins` 未配置 = 拒绝所有跨域请求（启动时 warn 一条）——要放开跨域必须显式配白名单；仅显式的本地/测试环境全放行，环境标识未识别的取值（未配置、拼错）同样按生产形态处理（见「变量引用」）；无 `Origin` 头的请求（非 CORS 请求）不受白名单影响（守护测试：`TestCORSModes`、`TestCORSNonProdAllowsAll`、`TestCORSUnrecognizedEnvRejectsCrossOrigin`、`TestCORSPassesNoOriginRequests`）。
- 白名单每请求读当前配置——**支持热重载**（未守护）。

## 登录限流

`[server.user].rate_limit` / `[server.admin].rate_limit`（登录防爆破两级限流，挂登录公开组）：

| 键 | 默认 | 语义 |
|---|---|---|
| `enabled` | `true` | `*bool`：缺省=开（安全默认），显式 `false` 才关（守护测试：`TestLoginRateLimitMounted`、`TestLoginRateLimitDisabled`）；每请求读取，开关热更生效（未守护） |
| `ip_per_minute` | `10` | IP 维度每分钟限额（未配置（0）取默认；负数报错） |
| `account_per_minute` | `5` | IP+账号维度每分钟限额（未配置（0）取默认；负数报错） |

- 两级限流：IP 级总量兜底 + 账号级精限（默认 10/5，见键表）；body 无 `account` 字段/解析失败回退纯 IP 键（fail-safe，缺字段不构成限流旁路）（守护测试：`TestLoginRateLimitFallbackToIP`、`TestLoginRateLimitBoundary`）。
- 双 store：Redis 启用 → 多实例共享精确计数（键前缀分端口隔离）（守护测试：`TestLoginRateLimitSharedAcrossInstances`、`TestLoginRateLimitRedisPortIsolation`）；未启用 → 内存令牌桶（ulule）单实例计数，clone 开箱零依赖。Redis 运行期故障 → 放行+告警（fail-open：限流为软保护，不连坐登录可用性，守护测试：`TestLoginRateLimitStoreErrFailOpen`）。
- 超限响应 429：`{"error","retry_after"}` + `X-RateLimit-*` 头（守护测试：`TestLoginRateLimitDefaultLimits`）。
- 限额为挂载期定值（limiter 随实例构造）——**改限额需重启**；仅 `enabled` 开关热更生效（未守护）。
- OIDC 公开组（`/oidc/providers/public`、`/oidc/providers/:id/authorize`、`/oidc/callback`）仅挂 IP 级一级限流（`middleware.IPOnlyRateLimit`），与登录组共用 `enabled` / `ip_per_minute`、键空间独立（守护测试：`TestIPOnlyRateLimit`、`TestIPOnlyRateLimitDisabled`）。

## 请求体上限

`[server].max_body_bytes`（协议级请求体上限，三端口共用一个键；用户端/管理端/开放面的基础中间件链各挂一环）：

| 键 | 默认 | 语义 |
|---|---|---|
| `max_body_bytes` | `10485760`（10MiB） | 单个请求体的字节上限；未配置（0）取 10MiB；负数启动报错（守护测试：`TestBodyLimitFallsBackToDefaultWhenUnset`、`TestValidateNumericRanges`）；每次请求读取，**支持热重载**（守护测试：`TestBodyLimitReadsLimitPerRequest`） |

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
| `shutdown_timeout` | `10`（秒） | 单端口优雅关停预算（秒）；未配置（0）取 10；负数启动报错（守护测试：`TestShutdownTimeoutFallsBackToDefault`、`TestValidateNumericRanges`）；**构造期定值，不支持热重载**（改后需重启） |

- 预算耗尽仍有未完成请求时 `http.Server.Shutdown` 返回错误，进程以非零退出码结束——对 systemd/k8s 呈现为停机失败。高负载部署（慢请求排空慢）可调大该值。
- 该值须小于全局关停预算（framework 管理器对整个逆序关闭的 30 秒缺省预算）——端口预算不小于全局预算时，端口预算永远等不到到期全局关停已先超时。

## HTTP 缓存

`[server.user].cache` / `[server.admin].cache` / `[server.openapi.cache]`（三端口同构；缺省关、显式开；整段挂载期构造，**改后需重启**）：

| 键 | 默认 | 语义 |
|---|---|---|
| `enabled` | `false` | 缺省关；开启需重启（挂载是启动期动作） |
| `addr` / `auth` / `db` | — | 缓存 Redis 连接（独立于主 `[data.redis]`） |
| `default_ttl` | `300` | 规则未写 `ttl` 时的缓存时长（秒）；未配置（0）取 300 秒 |
| `rules.path` | 必填 | 路由模板（gin FullPath）：目录隔离带端口段（`/user/account/users/:id`），域名隔离无端口段（`/account/users/:id`）；精确或 `path + "/"` 前缀命中，多条命中取后配置者——配置顺序即优先级；空或不以 `/` 开头启动报错（守护测试：`TestValidateHTTPCacheRules`） |
| `rules.ttl` | `default_ttl` | 本规则缓存时长（秒）；未配置（0）取 `default_ttl` |
| `rules.by_user` | `true` | 缺省按用户维度（缓存键含用户）；`false` = 已登录用户间共享；公开规则无效；开放面规则写 `false` 启动报错（恒按应用维度） |
| `rules.skip_query` | 无 | 不计入缓存键的查询参数（`v` 恒不计入） |
| `rules.scope` | 缺省 | 缺省 = 受保护路由；`public` = 公开路由（匿名缓存，仅用户端/管理端；开放面规则写 `public` 启动报错） |

- 配置解析（守护测试：`TestHTTPCacheConfigParse`）。
- 路由规则是**白名单**：不列 = 不缓存；只写 `enabled = true` 而无规则时不挂缓存件、全直通（守护测试：`TestHTTPCacheForGuardMountGate`）。
- 只缓存 GET 的 2xx 响应；缓存键 `httpCache:<端口>:<方法>:<路径>:<查询参数>[:uid=<用户ID>]`——键带端口维度，用户端与管理端互不命中（域名隔离下两端口 URL 路径相同）（守护测试：`TestHTTPCacheForGuardCachesListedRoutesOnly`）。
- 规则匹配与依赖包同语义：精确或 `path + "/"` 前缀，多条命中取后配置者（守护测试：`TestMatchRouteRule`、`TestHTTPCacheForGuardLastMatchingRuleWins`）；`skip_query` 指定的查询参数不计入键（守护测试：`TestHTTPCacheForGuardSkipsConfiguredQueryFields`）。
- 时长取值顺序：规则 `ttl` → `default_ttl` → 300 秒（缺省常量）（守护测试：`TestHTTPCacheForGuardTTL`）。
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
| `window_seconds` | `86400` | 判重窗口（秒）；未配置（0）取 86400、负数启动报错；挂载期定值，改后需重启 |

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
实例序列独立必撞 ID）；越界（<0 或 >1023）解析期报错。时钟回拨自动借上次
时间戳续发（单调不阻塞，告警一条）。

## 管理端操作审计

`[server.admin].audit`（admin 端口操作审计；查询面 `GET /admin/audit/audits`，经管理端鉴权、启动态门控——`enabled=false` 时查询面不注册（守护测试：`TestAuditEnabledGate`））：

| 键 | 默认 | 语义 |
|---|---|---|
| `enabled` | `false` | 默认关（用户裁定 2026-11-28），显式 `enabled = true` 才开（守护测试：`TestAuditMiddlewareDisabled`）；每请求读取，开关热更生效（未守护） |

- **迁移门控**：`audit_logs` 表所有权归 audit 模块（`modules/audit/migrate.go`，连接名经 `[modules.audit].db_connect` 缺省 platform）——启动时 `enabled=false`/未配置即不执行 AutoMigrate（全新库不建表）；**启用审计需重启**（迁移与查询面随启动态）；具名迁移关闭态返回跳过哨兵、不记账，开启后重启补建（守护测试：`TestMigrateEnabledGate`）。运行期热开 `enabled` 而表未建 → 写入失败走逐批 error 日志丢批路径（不 panic 不阻塞请求）（未守护）。

- 行字段：Port/Method/Route（路由模式，404 回退原始路径）/Status/LatencyMs/IP/UA/身份（guard 注入；登录端点回退 body 的 `account`）/TraceID（trace 关闭时零值）/参数快照（BodyDigest）。探针（`/ping`、`/healthz`、`/readyz`、`/endpoint`）与 `/storage` 静态资源免记（守护测试：`TestAuditMiddlewareRecords`、`TestAuditMiddlewareFormBody`、`TestAuditMiddlewareOversizedBodyNotTruncated`、`TestAuditMiddlewareSkipsFreeRoutes`）。`/endpoint` 是请求回显调试端点，仅在非生产环境挂载（守护测试：`TestEndpointRouteAbsentInProd`、`TestEndpointRouteAbsentForUnrecognizedEnv`）。
- 参数快照脱敏：GET 取 query、其余方法取 body（预读护栏：multipart 豁免退回 query；Content-Length 超 1MB 上限或未知即跳过预读——请求体原样到达 handler、快照退回 query）——body 形态与 CT 声明解耦（`{`/`[` 开头走 JSON 键扫描，其余 k=v 形态走键名脱敏路径，畸形 CT 不绕过键掩码）：敏感键（归一化包含匹配——键名小写、去 `_`/`-` 后含 `password`/`passwd`/`secret`/`token`/`authorization`/`apikey` 任一，或恰为 `key`；驼峰 `oldPassword`、`access_token` 等变体全命中）值掩 `****`，其余值 PII 掩码（手机号留前 3 后 4、身份证留前 4 后 4）；快照 ≤512 字节（守护测试：`TestSanitizeParams`、`TestSanitizeParamsSensitiveKeyVariants`、`TestDigestOfBodyShapeRouting`）。
- 异步批量落库不阻塞请求（缓冲 1024、攒批 64 条或 500ms）——**容忍丢条**：缓冲满即丢弃（原子计数、每 256 次告警一条，首条即告警）；落库失败即丢批（逐批 error 日志、无计数），均不反压业务；强合规项目自行加密落库（守护测试：`TestWriterDropWhenFull`、`TestWriterTickerFlush`）。

## 数据库方言

`[[data.persistent.connects]]` 的 `type` 取 `sqlite`（出厂，开箱即用）、`mysql`（含 `tidb`）或 `postgres`，连接串形态见样例配置的三段示例。模板支持并实测的数据库：SQLite3、MySQL 5.7+、PostgreSQL 18+——三种方言经同一迁移入口建表，表注释、`updated_at` 自动刷新、索引命名由入口按方言处理（守护测试：`TestAutoMigratePostgreSQLTableAndComments`、`TestAutoMigratePostgreSQLUpdatedAtTrigger`、`TestAutoMigrateAddsOnUpdateForMySQL`）。`[data.persistent]` 整段不可热重载。各方言的行为差异（字符串比较大小写、变长列长度校验、自增序列）见 `docs/deployment.md`「数据库方言」。

## Redis 连接

`[data.redis]`（主 Redis；整段连接构造期，不可热重载）：

| 键 | 默认 | 语义 |
|---|---|---|
| `enabled` | `false` | 缺省关；关闭态所有 Redis 连接不装配（含 connects） |
| `addr` / `auth` / `db` | — | 主 Redis 连接（注册名 `default`） |
| `connects` | 无 | 具名 Redis 连接（`[[data.redis.connects]]`，键 `name`/`addr`/`auth`/`db`）：按名注册进连接管理器，模块经 `[modules.<name>].redis_connect` 引用，多用途连接（独立键空间/独立实例）由此声明 |

- 连接名冲突启动报错：`connects` 彼此重名、或与内置名（`default`/`session:user`/`session:admin`/`cache`）撞名——内置名保留，`cache` 撞名放行会被缓存存储注册静默顶替（守护测试：`TestInitRedisRejectsDuplicateConnects`）。
- 会话两只连接随主连接装配（`session:user`/`session:admin`），DB 取 `[server.user.session].db`/`[server.admin.session].db`（缺省 10/11——键空间按端口隔离）。
- 缓存存储连接独立（`[data.cache.redis]`，注册名 `cache`），与主 Redis 可分库。
- 消费方统一经 `global.Redis().Get(<连接名>)` 取用，连接清单见 `docs/architecture.md`「全局组件访问」（守护测试：`TestRedisManagerDisabled`）。

## 模块私有段

`[modules.<name>]` 段是模块的私有配置通道（模块名 = 段名 = 包目录名），两种消费形态：

### 声明式结构体（推荐）

模块定义私有配置结构体并在 `Register()` 相位登记，运行期读当前生效配置：

```go
// 模块私有配置结构体（toml tag 标注键名）——示范范本：account（modules/account/internal/helper/module_config.go）
type ModuleConfig struct {
	OIDC OIDCConfig `toml:"oidc"`
}
type OIDCConfig struct {
	Enabled bool `toml:"enabled"` // OIDC 统一身份认证登录（缺省关）
}

// Register 相位登记（模块名 = 段名 = 包目录名）
func registerModuleConfig() {
	config.RegisterModuleConfig[helper.ModuleConfig]("account")
}

// 业务侧运行期读取
func OIDCEnabled() bool {
	cfg, ok := config.Module[ModuleConfig]("account")
	return ok && cfg.OIDC.Enabled
}
```

- 段缺席或未配置返回零值与 `false`——未配置不是错误，模块自备缺省（守护测试：`TestModuleReadsDeclaredConfig`）。
- `db_connect` 是平台级键（由平台承接，缺省 `platform`），模块结构体不得声明（含经匿名嵌入间接声明），登记即 panic；空模块名、非 struct 类型、同名异类型重登记同样在登记期 panic，同名同类型重登记幂等（进程内重复 Register、测试复跑）（守护测试：`TestRegisterModuleConfigPanics`）。
- 登记即把模块名计入段名核对的合法值域（与装配清单名集合并存）；登记了结构体却不在装配清单的模块名（拼错或模块未安装）解析时告警——仅在装配清单已登记（名集合非 nil，即经 `RegisterModuleNames` 登记过）时核对，无清单（如未经装配入口的测试进程）不核对（守护测试：`TestModuleConfigDeclaredOutsideManifestWarns`）。
- 段内未声明的键（拼错、退役键）解析时与平台段同一条告警点名（父键与叶子键都列）（守护测试：`TestModuleConfigDeclaredUndeclaredKeyWarns`）；类型写错启动报错并点名 `[modules.<名>]`（行号相对本段）（守护测试：`TestModuleConfigDeclaredTypeMismatchFails`）。
- 段级解码取变量引用展开与覆盖层合并后的最终值：`${VAR}` 照常展开（守护测试：`TestModuleConfigDeclaredVariableExpansion`），覆盖层可覆盖模块段键（守护测试：`TestModuleConfigDeclaredOverlayMerged`），嵌套表与数组正常解码进结构体（守护测试：`TestModuleConfigDeclaredDecodesNestedAndArrays`）。
- **整段不可热**：段变更拒绝整次重载、需重启（见「热重载边界」）。
- 示范范本：account `[modules.account.oidc]`（`modules/account/internal/helper/module_config.go`，OIDC 门控读侧即经此形态）。

### `Extras` 回退（未声明结构体的模块）

```toml
[modules.audit]           # audit_logs 表可迁独立库
db_connect = "platform"
```

段内直接写下的键与嵌套表整棵进模块的 `Extras`，由模块自行断言解析、不告警——与此前行为一致；嵌套表不以表头形式声明亦可（隐式中间表形态如 `[modules.<name>.a.b]`，未写 `[modules.<name>.a]` 表头时整棵子树同样随表值可达）。段名无对应模块（拼错或模块未安装）解析时告警（守护测试：`TestModuleConfigUndeclaredModuleKeepsExtras`、`TestModuleConfigExtras`、`TestParseConfigWarnsUnknownKeys`、`TestParseConfigWarnsUnknownModuleSections`）。新模块一律走声明式结构体；`Extras` 退役时点随 rbac 迁移完成。

## 定时任务

| 键 | 默认 | 语义 |
|---|---|---|
| `job.timeout` | `3600`（未配置即取此值） | 单轮任务执行超时（整数秒）；`0` 关闭；任务登记项声明 `Timeout` 时以任务为准。超时轮记入 `failed_jobs`，原因列以「超时：」开头（守护测试：`TestJobTimeoutSavedToFailedJobs`、`TestJobTimeoutPrecedence`）；负数取值启动报错（守护测试：`TestValidateJobTimeoutMovedIntoNumeric`） |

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

## OIDC 统一身份认证

account 内置可选登录域，`[modules.account].oidc` 段声明式结构体（缺省关；**改后需重启**——`[modules.*]` 整段不可热）：

| 键 | 默认 | 语义 |
|---|---|---|
| `enabled` | `false` | `true` 时管理端挂载 OIDC 15 条路由（身份源管理/账号绑定/授权回调）；`false` 路由不挂、回调豁免不登记，**两张表（`oidc_providers` / `oidc_account_binds`）仍随 `auto_migrate` 建立**（与 audit 关闭态不建表不同） |

启用前置条件：

- **`[app].encryption_key` 必须配置**：身份源 `client_secret` 经平台凭证加密密文落库，未配置时保存带密钥的身份源被拒（错误码 11023）；响应只出 `HasClientSecret` 布尔、密文不回显（守护测试：`TestProviderCreate`）
- **`[data.redis]` 必须启用**：授权 state（一次性、5 分钟 TTL）与会话存储走主 Redis，不可用时报 11011 不降级（守护测试：`TestCallbackBindPurposeAndCSRF`）
- **prod 的 `[server.admin].cors.origins`**：动态回调地址（`redirect_uri` 非固定）要求回调 origin 与前端同站或在 CORS 白名单内——白名单配置见「CORS 跨域白名单」；固定 `redirect_uri` 优先（后端直达形态免 CORS 依赖）
- **`[server.admin].rate_limit`**：OIDC 公开组（身份源列表/发起授权/回调）挂仅 IP 级一级限流（`IPOnlyRateLimit`），与登录两级限流共用 `enabled` / `ip_per_minute`、键空间独立（守护测试：`TestIPOnlyRateLimit`）

安全语义注记见 `docs/notes.md`「安全警告」OIDC 条。

## 日志

`[app.log]`（装配见 `internal/logger`；字段注释另见 `config.example.toml`）：

| 键 | 默认 | 语义 |
|---|---|---|
| `dir` | `storage/logs` | 文件日志目录（按运行形态分子目录）；`stdout_only = true` 时不创建目录与文件（守护测试：`TestLoggerNewStdoutOnlyCreatesNoDir`） |
| `level` | `info` | 本地日志级别（debug/info/warn/error） |
| `format` | `text` | 行格式：缺省文本；`json` 写 JSON 行（云上采集普遍按 JSON 解析，容器/采集器形态常与 `stdout_only` 搭配） |
| `std_print` | `false` | 落文件的同时镜像一份到控制台 |
| `stdout_only` | `false` | **只写控制台、不落文件**——不创建目录与文件，`std_print` 此时无意义；容器 + 采集器形态与 `format = "json"` 搭配（守护测试：`TestLoggerNewStdoutOnlyCreatesNoDir`） |
| `http_log` | `true` | 是否打印 http 访问日志 |
| `http_log_only_error` | `true` | 是否仅打印 http 错误日志 |

`[app.log.ship]` 进程内 OTLP/HTTP 直写云端日志（缺省关；管道装配见 `internal/telemetry`）：

| 键 | 默认 | 语义 |
|---|---|---|
| `enabled` | `false` | 总开关；`true` 而 `endpoint` 为空仅启动告警（日志不上云，本地落盘照旧），不报错（守护测试：`TestInitShipEnabledEmptyEndpointWarns`） |
| `endpoint` | `""` | OTLP/HTTP 接入点。**无前缀取 HTTPS**（云厂商接入点默认 TLS——与 `[app.trace].otlp_endpoint` 无前缀走明文相反），`http://` 前缀走明文；带 URL 路径时整串作 URL（如 `https://<host>/opentelemetry/v1/logs`，无 scheme 的路径形态自动补 `https://`），路径为空或 `/` 用缺省口 `/v1/logs`；解析失败或缺 host 启动报错、不静默回落 localhost（守护测试：`TestBuildLoggerProviderRejectsInvalidEndpoint`、`TestBuildLoggerProviderEndpointWithURLPath`） |
| `level` | `""`（= 同本地 `level`） | 上报级别（debug/info/warn/error，大小写不敏感）；非法取值启动告警并回落本地级别（守护测试：`TestInitShipLevelInvalidFallsBackWithWarn`） |
| `headers` | 空 | 随请求附带的 HTTP 头（鉴权与目标标识，如腾讯云 CLS 的 `Authorization` 与 `topic_id`）；密钥经变量引用注入、明文不进配置文件 |

- **不热重载**：`[app.log]` 整段（含 `[app.log.ship]`）在不可热清单内，改动需重启；重载触及即整次拒绝（与 `[app.trace]` 同口径，见「热重载边界」）（守护测试：`TestDiffUnhotReloadable_LogShipChange`）。
- **变量引用纪律**：`headers` 值的展开发生在配置加载期、与 `enabled` 无关——`${VAR:?…}` 强制引用会让变量在 ship 关闭时也成必填；接云日志用 `${VAR}` / `${VAR:-缺省}`（语法见「变量引用」）。
- **与 `[app.trace]` 的关系**：ship 开启而 `[app.trace]` 关闭时启动告警——上报记录带不上 `trace_id`/`span_id`，云端按 trace 关联的前提是本地先开 trace（守护测试：`TestInitShipEnabledTraceDisabledWarns`）。
- **上报内容**：记录带 severity number/text（DEBUG=5、INFO=9、WARN=13、ERROR=17、FATAL=21——高于 Error 的自定义 slog 档位），body 为日志消息，属性为预绑属性加记录属性（属性组展平为 `g.k`）；请求链路上的记录带 `trace_id`/`span_id`（span 已结束仍带）；资源属性四项（`service.version` 为空时不挂）——`service.name` 取 `[app].id`（留空回落二进制名）、`service.version` 取构建版本、`deployment.environment` 取 `[app].env`、`app.run_mode` 取运行形态；日志管道构建之前的启动期记录只进本地输出、不 ship。
- **量与失败语义**：上报经有界队列（缺省 2048 条，满时丢最旧——「丢弃记录」告警经 otel 内部 logger 落 stderr、不进应用日志）；导出失败经 otel 错误处理器记一条 `otel error` 行，**只落本地、不再入上云队列**（落文件、`stdout_only` 形态落控制台——否则错误行会被再次送进同一导出管道，连接级故障下自激并挤占队列、把真实记录挤掉），错误行节奏分两类——仅 HTTP 429/502/503/504 属可重试失败，按缺省退避窗口重试（5 秒起、封顶 30 秒、1 分钟后放弃），约每分钟一条；连接级失败（连接拒绝、DNS 解析失败、TLS 握手错——如 endpoint 漏 `http://` 前缀指到明文 collector、自签证书不受信）**不重试**，导出即刻报错、批量导出缺省每秒一轮，即约每秒一条——只在本地可见，队列里始终只有真实记录，云端恢复后的尾批不受影响。停机先摘 ship 挂件再 flush 尾批（守护测试：`TestAttachShipHandlerForwardsAndFlushesOnRelease`、`TestOtelErrorBypassesShip`）。
- **二选一**：ship 是进程内直写云端——开启后不要再对同一份日志另挂采集器上云（双份入库）；采集器路径与接入配方见 `docs/deployment.md`「云日志接入」。

## 链路追踪

`[app.trace]`（装配见 `internal/telemetry`；字段注释另见 `config.example.toml`）：

| 键 | 默认 | 语义 |
|---|---|---|
| `enabled` | `false` | 总开关：关闭 = 全局 noop（provider/propagator），零开销（守护测试：`TestInitDisabledNoopProvider`） |
| `otlp_endpoint` | `""` | OTLP collector 地址（`host:port`，`http://`/`https://` 前缀自动剥离）；`http://`（或无前缀）走明文（TLS 终结交由反代/collector 前置），`https://` 走 TLS（自签证书需系统信任或反代终结）；**空 = 不上报**，span 仍 recording，`trace_id`/`span_id` 仅进本地日志关联（守护测试：`TestInitEnabledNoEndpointRecordingSpan`、`TestInitHttpsEndpointAccepted`） |
| `sample_ratio` | 缺省 `0.0`（= 全丢弃），手写段必须显式设置；推荐 `1.0` | 采样率 0.0~1.0，越界启动报错（0.0-1.0 之外即拒：0=全丢弃、1=全采样）；采样器为 `ParentBased + TraceIDRatioBased`——带远端父链的请求跟随父决策，本地根按比例（守护测试：`TestInitSampleRatioZeroDropsAll`） |
| `db_span` | `false` | GORM SQL span（`db <op>`，属性含 db.system/rows/elapsed）（守护测试：`TestInitDBInjectsGormPluginWhenDbSpan`） |
| `redis_span` | `false` | go-redis 命令 span（`redis <cmd>`）（守护测试：`TestCacheAndLockerProduceRedisSpan`） |

> **注意**：`[app.trace]` 段为手写新增时（存量部署升级场景），`sample_ratio` 缺省取 Go 零值 `0.0` 即全采样丢弃——`enabled=true` 后日志仍无 `trace_id` 多属此因，需显式配置 `sample_ratio=1.0`（守护测试：`TestInitSampleRatioZeroDropsAll`）。`config.example.toml` 已显式写 `1.0`，照抄示例段则无此陷阱。

- **本段不支持热重载，改动需重启**：TracerProvider 采样器在装配期固化、运行期不可切换（enabled/采样率/endpoint 的增改都走重启）；重载触及本段即整次拒绝（与 DB/Redis 连接同一口径，见「热重载边界」）（未守护）。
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

`watch_config_enabled = true` 开启配置热重载（该开关自身改后需重启）：watcher 监听加载链给出的监听集合——启动实际读取的文件（主配置文件、叠加的覆盖层与 `.env`）外加启动时缺席的 `.env` 与当前档位的覆盖层（运行期才创建的同样触发重载；原子保存换 inode 不失效）——集合内任一文件变更即以启动时的同一份入参重跑加载链（守护测试：`TestBootWatcherUsesLocalFile`、`TestLoad_WatchSetIncludesAbsentFiles`、`TestReloadConfigReloadsOnOverlayChange`、`TestReloadConfigReloadsOnEnvFileChange`、`TestReloadConfigReloadsOnEnvFileCreatedAtRuntime`、`TestFileServerWatchAfterRemoveRecreate`、`TestFileServerWatchAfterRenameReplace`）。重载是原子整体替换（`config.Swap`，并发读安全，守护测试：`TestSwapAtomicity`、`TestConcurrentSwapAndRead`）：

- **可热段**（每请求读当前配置的件消费：CORS 白名单、限流/幂等/审计的 `enabled` 开关、请求体上限、静态资源段、`app.name`）变更即时生效，不发拒绝日志（守护测试：`TestReloadConfigAcceptsHotChange`、`TestConfigReloadHotFieldsNoWarn`）。
- **不可热段**（构造期/装配期定型，清单见下）变更**拒绝整次重载**：候选配置不 Swap、当前生效配置保留旧值，error 日志 `config reload rejected` 列出需重启的变更字段；同一次落盘里的可热段变更也不单独生效（整次拒绝，守护测试：`TestReloadConfig_MixedChangeRejectsWholeReload`）；拒绝无粘性——把不可热段改回原值后，下一次可热变更照常被接受（守护测试：`TestReloadConfigRejectsUnhotChange`、`TestConfigReloadEnvChangeWarns`、`TestReloadConfig_RejectionHasNoStickyState`）。

新配置段漏登记两表即红（守护测试：`TestHotReloadBoundaryCoversAllSections`）。不可热段清单：

- `[app.log]` **整段**（日志级别在 logger 构造期烤进 handler、`[app.log.ship]` 在管道装配期接线——热改不生效，须重启；守护测试：`TestDiffUnhotReloadable_LogShipChange`）
- `app.env`、`app.id`、`app.secret`、`app.session_mode`、`app.access_token_ttl`、`app.idgen_worker_id`、`app.encryption_key`、`app.watch_config_enabled`、`app.config_poll_interval`（轮询器启动期读入）、`app.pprof_*`、`[app.trace]`、`[app.metrics]`、`[app.admin]`
- `server.<port>.addr` / `isolation` / `shutdown_timeout` / `[server.<port>].session` / `[server.<port>].cache`（整段：连接、时长与规则挂载期构造）/ 限流限额 / 幂等窗口
- `[data.persistent]`、`[data.redis]`、`[data.locker]`、`[data.cache]`（连接构造期）
- `[consumer]` / `[producer]` 的 engine 与各引擎段（运行器接线期）
- `[job]`（任务超时在 crontab 启动期读入任务包装链）
- `[modules.*]` **整段**（模块私有配置：声明结构体与 `Extras` 一并——首版整段不可热，守护测试：`TestConfigReloadModuleSectionChangeRejected`）

## 配置文件与分层

- **主配置文件**：缺省 `storage/config/config.toml`；`-conf=<路径>` 指定其他文件，多个路径逗号分隔、依序合并（后者表深合并覆盖前者，守护测试：`TestParam_MainConfigFiles`、`TestLoad_MultipleMainFilesInOrder`），也支持远程 URL（`-conf=https://www.domain.com/app/config.toml`）；多值中至多一个远程 URL——远程 URL 下载后都落同一个本地文件 `storage/config/config.toml`，多个远程 URL 会相互覆盖、解析即报错（守护测试：`TestResolveMainConfigFilesRemoteAtMostOne`）；远程 URL 的传输安全、签名校验、轮询与 SIGHUP 见下节「远程配置」
- **缺文件即报错**：`config.toml` 不存在时启动报错并指明起步操作，不自动复制 example（守护测试：`TestGetConfigFilenameEmptyMissingFailsLoud`、`TestGetConfigFilenameExplicitMissingNoCopy`、`TestGetConfigFilenameFastPathNoSideEffect`）；起步路径见 `storage/config/config.example.toml` 文件头说明（`mooth init` 生成安全本地配置，或手工复制 example 后按头注释配置 `.env` 与 `-env`）
- **环境分层覆盖**：启动期环境标识（解析见「变量引用」）决定叠加主配置同目录的覆盖层 `<主文件去扩展名>.<档位>.toml`（档位 prod/local/test，如 `config.toml` 的 local 档即 `config.local.toml`，守护测试：`TestOverlayPath`）。合并规则：表深合并、标量覆盖、`[[x]]` 表数组追加、`x = [...]` 静态数组整体替换（守护测试：`TestMergeTree_ScalarOverrideAndNestedMerge`、`TestMergeTree_ArrayHashAppends`、`TestMergeTree_StaticArrayReplaces`）；覆盖层引入基线没有的顶层段告警一次（提示段名可能拼错），段照常并入（守护测试：`TestMergeTree_WarnsUnknownTopLevel`、`TestLoad_AppliesOverlayAndDotenv`）
- 覆盖层缺失不算错误（只加载主配置，守护测试：`TestLoad_OverlayMissingIsFine`）；存在但不可读报错（守护测试：`TestLoad_UnreadableOverlayErrors`）

### 远程配置（-conf 为 URL）

`-conf=https://…` 时启动期从该地址拉取主配置、验签通过后落盘 `storage/config/config.toml`（原子写：同目录临时文件后 rename，读取方任何时候只见完整的旧文件或完整的新文件），首拉失败即启动失败；之后的加载链（覆盖层叠加、变量展开、校验、热重载）统一读本地文件——远程只在启动期下载一次，运行期更新走轮询与 SIGHUP。

- **仅 https**：`-conf=http://…` 缺省启动报错，文案点名 `-conf-allow-http` 旗标；显式放行后解析仍告警（`remote config over plain http`）——明文链路上的配置与签名可被整体替换（守护测试：`TestNewRemoteHTTPPolicy`、`TestGetConfigFilenameHTTPPolicy`）
- **传输口径**：单次拉取（含重定向链）总超时 10 秒；重定向至多 10 跳，且拒绝 https→http 降级（降级判定看每一跳的前一请求，http 起步经 https 再回 http 同样拦下，守护测试：`TestFetchRejectsDowngradeRedirect`）；响应体上限配置 10 MiB、签名文件 4 KiB，超限报错不落盘（守护测试：`TestPullRejectsOversizedBody`）
- **签名校验（`-conf-pubkey=<文件>`，可选）**：公钥文件为 PEM（PKIX 格式，类型须为 `PUBLIC KEY`）或 base64 标准编码的裸 32 字节 ed25519 公钥，两种形态等价、base64 均容忍折行与任意 ASCII 空白（GNU `base64` 缺省按 76 列折行不影响，守护测试：`TestNewRemotePubKeyFormats`、`TestPullAcceptsFoldedBase64Signature`）。给了公钥，远程须在同一 URL 的路径后加 `.sig` 发布签名文件（`config.toml` → `config.toml.sig`；查询串原样保留、`.sig` 插在查询串之前——签名 URL 常靠查询串带令牌，守护测试：`TestPullSignatureURLKeepsQuery`）；签名文件为 base64 标准编码的 64 字节 ed25519 签名（同样容忍折行与空白），验签对象是配置原始字节（不做规范化——等价的 TOML 写法也是不同字节，签发与发布须字节一致）。启动期验签失败拒绝启动；运行期（轮询/SIGHUP）验签失败保留旧配置、本地文件不动，且条件请求验证器不推进——下次拉取仍取全量、坏内容不会以 304 蒙混（守护测试：`TestGetConfigFilenameRemoteSignatureMismatchFails`、`TestRemotePollerBadSignatureKeepsOld`、`TestPullFailedVerificationKeepsPreviousValidators`）。签发命令见 `docs/deployment.md`「远程配置：签名与轮询」
- **不给公钥**：启动 WARN `remote config signature verification disabled (no -conf-pubkey)`——配置中心到进程的链路无完整性校验，风险口径见 `docs/notes.md`「安全警告」
- **公钥配本地路径**：本地文件不经传输、无签名可验，公钥不生效，启动告警 `-conf-pubkey ignored: config is a local path`（守护测试：`TestGetConfigFilenameLocalPubKeyIgnored`）
- **远程只提供主文件**：环境覆盖层与 `.env` 仍从本地读——变量引用的取值（`SECRET` 等明文）不进配置中心（守护测试：`TestLoad_AppliesOverlayAndDotenv`）
- **轮询**：`[app].config_poll_interval`（整数秒；`*int` 区分未配置与显式 0——未配置取 60 秒、显式 0 关闭轮询、负数解析期报错，守护测试：`TestValidateNumericRanges`）；轮询器启动期读入，**改后需重启**。只在 `-conf` 为远程 URL 时登记（本地路径无远程源不登记，守护测试：`TestBootWiresRemotePollerAndSIGHUP`）；置 0 后运行期仅剩 SIGHUP 手动触发。条件请求带 `If-None-Match`/`If-Modified-Since`，服务端不支持（无缓存头）则回退比对内容；无变化不进重载链（守护测试：`TestPullConditionalNotModified`、`TestPullSameContentNoWrite`、`TestRemotePollerNoChangeNoReload`）。拉取失败 WARN 并保留旧配置，连续失败达 3 次起每次升级 error，成功一次归零（守护测试：`TestRemotePollerFailuresResetOnSuccess`）
- **SIGHUP 手动触发一次**（`kill -HUP <pid>`）：远程模式先拉取，**拉取成功即无条件重载**（无变化静默——由重载链深度比较吸收，不替换、不输出完成日志；watch 关闭时它是本地覆盖层与 `.env` 改动的生效通道，也是落盘成功而重载失败后的免重启恢复通道）；拉取失败只记日志不中断；本地模式直接重读文件；日志 `config reload triggered by SIGHUP`（守护测试：`TestSIGHUPTriggersReload`、`TestRemoteSIGHUPReloadsEvenWithoutChange`）
- **重载同入口**：轮询、SIGHUP 与 watcher 三个入口经同一重载链互斥串行——并发触发同一份内容只出一条重载日志（守护测试：`TestReloadConfigConcurrentSingleLog`）；候选与当前生效配置深度相等时静默返回（告警仍输出）；重拉的配置里不可热段变更同样拒绝整次重载（守护测试：`TestRemotePollerUnhotChangeRejected`）

## 变量引用

### 语法与取值次序

任意字符串值可写变量引用；bool/int 等非字符串值不替换，一轮替换不做递归——变量值里再出现 `${…}` 不二次解析，`$${` 转义为字面 `${`（守护测试：`TestExpandTree_Syntax`、`TestExpandTree_SkipsNonString`、`TestExpandTree_NoRecursiveExpansion`、`TestExpandTree_NestedAndSlices`、`TestExpandTree_ArrayOfTablesDecodedByBurntSushi`）：

| 形态 | 语义 |
|---|---|
| `${VAR}` | 未设置展开为空串 |
| `${VAR:-default}` | 未设置或为空取缺省值 |
| `${VAR:?消息}` | 未设置或为空启动报错，文案含配置键路径与变量名（守护测试：`TestExpandTree_RequiredMissing`、`TestLoad_RejectsRequiredVar`） |

- **取值优先级**：进程环境 > `.env` 文件；主源未命中的变量落到 `.env`——两者互为补充而非二选一（守护测试：`TestChainedVars_PrimaryWins`、`TestLoad_AppliesOverlayAndDotenv`）。进程环境里**设为空串**的变量同样算命中、遮蔽 `.env` 的同名值（容器编排里只列变量名不赋值的形态——如 compose 的 `environment: - SECRET`——常落成这种空串），不会回落 `.env`；而 `${VAR:-缺省}` 把空串视为未设置、照常取缺省（守护测试：`TestChainedVars_PrimaryWins`、`TestExpandTree_Syntax`）。解析与热重载同入口生效（守护测试：`TestParseConfig_ExpandsProcessEnv`）
- **只落值不参与结构**：变量值只写到被引用的键上——值里的引号、换行与段头不会注入出新的配置键（守护测试：`TestLoad_NoInjectionThroughVariable`）
- **Docker secrets 约定**：变量值为 `file:<路径>` 时读取文件内容并去首尾空白作为取值；文件缺失或内容为空均启动报错，不静默成空串（守护测试：`TestResolveFileRef_ReadsTrimmed`、`TestResolveFileRef_MissingFile`、`TestResolveFileRef_RejectsEmptyFile`、`TestExpandTree_FileRefThroughSource`）。判定只看取值前缀、不区分配置键——**任何**变量取值以 `file:` 开头都会被当文件读取；非密钥的值需要以 `file:` 开头时直接写在配置里、不经变量

出厂 example 的密钥类键（`app.secret`、`app.encryption_key`、管理员密码、各 Redis auth、数据库 DSN）均为变量引用形态，明文不入仓——起步时在 `.env`（或进程环境/平台 secret 注入）给出对应变量。

### .env 文件

`.env` 位于首个主配置同目录，`-env-file=<路径>` 可指定其他位置；文件不存在按未提供处理，不报错。格式与 docker compose 的 `.env` 兼容：`NAME=值` 逐行键值（同名变量后者覆盖前者），`#` 注释行跳过，`export` 前缀剥离，首行 UTF-8 BOM 剥离；单引号值取字面（不处理转义），双引号值处理 `\\`、`\"`、`\n`、`\t` 转义且闭合引号后的行内注释忽略，引号未闭合按无引号处理（开头的引号是值的一部分），无引号值截到行内注释（「空格+#」）前；行内 `#` 出现在引号值内不算注释（守护测试：`TestParseDotenv_Basic`、`TestParseDotenv_EscapesInDoubleQuotes`、`TestParseDotenv_QuotedThenInlineComment`、`TestParseDotenv_UnclosedQuoteFallsBackToUnquoted`、`TestParseDotenv_StripsBOM`、`TestParseDotenv_HashInsideValueKept`、`TestLoadDotenv_MissingFileIsNil`、`TestParseDotenv_RejectsMalformed`）。解析失败报错带文件路径（守护测试：`TestLoad_DotenvParseErrorNamesFile`）。`.env` 恒作回退变量源参与热重载：文件变更同样触发重载，喂给可热段的变更即时生效、喂给不可热段的变更被拒绝（守护测试：`TestReloadConfigReloadsOnEnvFileChange`）；启动时缺席、运行期才创建的 `.env` 同样纳入监听并在重载时读取（守护测试：`TestReloadConfigReloadsOnEnvFileCreatedAtRuntime`）。

### 环境标识（-env）

启动期环境标识按四级优先级取值：`-env=<profile>` 旗标 > 进程环境变量 `<前缀>_APP_ENV` > `.env` 文件的 `<前缀>_APP_ENV` > 配置 `[app].env`——前三级都是启动期输入，配置文件绕不过；命中值决定叠加的覆盖层档位并写入最终配置（先于校验，出厂密钥拦截等按最终环境判定）（守护测试：`TestResolveStartupEnv_Priority`、`TestLoad_ProfileFromFlagOverridesFileEnv`、`TestLoad_DotenvAppEnvDrivesOverlay`、`TestLoad_FlagBeatsDotenvAppEnv`）。前缀经 `QST_ENV_PREFIX` 指定（去首尾空白，缺省 `QST`）——克隆项目可保留自有品牌的变量名（如 `DEPLOYX_APP_ENV`），同机多实例也不互扰（守护测试：`TestEnvKey_CustomPrefix`）。

- **环境标识不要写成变量引用**：`[app].env` 写作 `"${VAR}"` 不参与覆盖层选层——档位推导发生在变量展开之前，引用只决定展开后的最终取值；环境标识经 `-env` 旗标或 `<前缀>_APP_ENV`（进程环境 / `.env`）给出（守护测试：`TestLoad_EnvReferenceDoesNotDriveOverlay`）。

合法取值（大小写不敏感）：`prod`/`production`=生产、`local`/`localhost`=本地、`test`/`qa`=测试；**只有显式的本地与测试才是非生产**（驱动 CORS fail-secure、出厂密钥拦截、调试开关、`/endpoint` 挂载等），其余取值（未配置、拼错如 `dev`/`staging`）一律按生产形态处理并在解析时告警，出厂密钥未更换则启动报错；未识别取值不参与选层——不回落 `[app].env` 推导档位、不叠加文件档位的覆盖层（守护测试：`TestEnvClassifies`、`TestValidate_UnrecognizedEnvWarns`、`TestValidate_DefaultSecretRejectedInProd`、`TestLoad_UnrecognizedStartupEnvSkipsOverlay`）。

### 测试与约定变量

```bash
export TEST_CONFIG_PATH=/path/to/config.toml   # 仅测试进程生效（testhelper 配置发现优先级之一）
export TEST_REDIS_ADDR=redis:6379              # testhelper：六处 redis 段地址改写为该值（去首尾空白）
export PG_TEST_DSN='host=postgres user=postgres password=ci-only dbname=platform port=5432 sslmode=disable'  # testhelper：platform 连接切 PostgreSQL；配置须含 platform 连接，否则报错
```

后两个变量由 testhelper 在配置加载之后、数据库初始化之前消费（`-short` 单测档不触发）：`TEST_REDIS_ADDR` 写六处 redis 段地址——`[data.redis]`（含 `[[data.redis.connects]]` 具名连接）、`[data.cache.redis]`、`[data.locker.redis]`、`[consumer.redis]`、`[producer.redis]`（守护测试：`TestSetupInfraOverridesRedisAddrFromEnv`）；`PG_TEST_DSN` 把名为 `platform` 的持久化连接切到 PostgreSQL（驱动置 `postgres`、DSN 换为该值），配置缺该连接名则 setup 报错（守护测试：`TestSetupInfraOverridesPostgresFromEnv`、`TestSetupInfraOverridesPostgresRequiresPlatformConnect`）。redis/cache/locker 三档启用位同样随 setup 选项程序化写入（守护测试：`TestSetupInfraOverridesEnableTriad`）；凭证加密密钥与 JWT 密钥（`[app].secret`）在配置留空时由 testhelper 注入固定测试值、非空保持原值（守护测试：`TestSetupInfraOverridesInjectsTestEncryptionKey`、`TestSetupInfraOverridesInjectsTestJWTSecret`）。

测试进程（`testhelper` 的 setup）禁用 `.env`：主文件同目录的开发者 `.env` 不泄进测试——变量引用取不到它的值，它的 `<前缀>_APP_ENV` 也不翻转测试档位（测试档位由 `SetupOptions.Env` 以旗标级注入，守护测试：`TestSetupEnvDrivesOverlayDiscovery`、`TestSetupIgnoresDotenvNextToConfig`）。

## 配置验证

```bash
./main -conf=config.toml -mode=user
```

加载链 fail-loud：配置文件缺失、必选变量（`${VAR:?消息}`）未设置、`file:` secrets 文件缺失或为空、覆盖层存在但不可读，均启动报错；校验不过同样报错（连接名重复或为空、`isolation` 非法取值、出厂默认密钥上生产、`[job].timeout` 负数等，守护测试：`TestValidate_DuplicateConnectName`、`TestValidate_IsolationIllegalValue`、`TestValidate_DefaultSecretRejectedInProd`、`TestValidateJobTimeoutMovedIntoNumeric`）。未识别的键（结构体没有对应字段的键——拼错的键、已退役的键与段）不生效，解析时告警并列出键名，只告警不报错：存量配置带退役键不会导致启动失败。未声明结构体的模块段内键不在告警之列；声明了结构体的模块段内未声明键同样点名告警（见「模块私有段」）；段名无对应模块告警。环境标识未识别、链路采样率未配、`secret`/`encryption_key` 留空的告警同走此通道。启动与热重载都经同一解析入口：启动期告警在日志初始化之后输出到应用日志（配置解析先于日志初始化，直接输出只到标准错误流、进不了文件日志），热重载同路径且只在重载被接受时输出（守护测试：`TestParseConfigWarnsUnknownKeys`、`TestParseConfigReturnsWarnings`、`TestReloadConfigEmitsWarnings`、`TestServerLifecycleConfigWarningsInAppLog`）。

**数值口径**：数值键负数与越界一律**解析期报错**（带上界的键：`[app].idgen_worker_id` 合法 0-1023、`[app.trace].sample_ratio` 合法 0.0-1.0），报错文案点名键、实际取值、合法范围与 0 的语义（守护测试：`TestValidateNumericRanges`）；启动与热重载同口径——重载候选校验不过即拒绝整次重载。0 一律放行：缺省型取缺省（消费点经 `internal/config/defaults.go` 的取值方法补齐——缺省值单一来源）；0 自带语义的键按自身语义生效：`[job].timeout` 0 = 关闭超时、Redis `db` 0 = 缺省库、`[app].idgen_worker_id` 0 = 单进程形态、`[app.trace].sample_ratio` 0 = 全丢弃、`[app].config_poll_interval` 0 = 关闭轮询。example 与本文档写着的缺省数字由守护测试与常量对拍（`TestExampleDefaultNumbersMatchConstants`、`TestDocsDefaultNumbersMatchConstants`），任一侧漂移即测试失败。
