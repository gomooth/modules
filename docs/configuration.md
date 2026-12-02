# 配置说明

配置字段清单及注释见 `storage/config/config.example.toml`；`config.toml` 不存在时启动会自动复制一份自 example（`-conf` 走缺省流程时）。本文只记录 toml 表达不出的行为特性。

## 端口与形态

| 段 | 端口 | 鉴权 | 说明 |
|----|------|------|------|
| `[server.user]` | :8000 | JWT + 角色 | 用户端（登录用户） |
| `[server.admin]` | :8001 | JWT + 角色（独立） | 管理端；`[server.admin].session.db` 默认 11 |
| `[server.openapi]` | :8002 | AppID + 签名 | 三方开放面 |

- 用户端/管理端为独立引擎：各自 addr/host/cache/session，可分进程部署（`-mode=user|admin`）。
- 会话键空间按端口隔离（Redis DB user=10/admin=11）：同一用户两端登录互不顶号、注销不连坐。

## 端口隔离模式

`[server.<port>].isolation`（缺省无需配置：admin/user=`path`、openapi=`domain`；取值仅 `path`/`domain`，非法值启动报错；**改后需重启**，不参与热重载——路由挂载是启动期动作）：

- `path`（目录隔离）：同域名部署，URL 带 `/admin` `/user` `/openapi` 端口段，反向代理按首段路由
- `domain`（域名隔离）：每端口独立域名（如 `admin.example.com`），URL 无端口段

URL 形态与切换检查单见 `docs/deployment.md`「端口隔离与 URL 约定」；前缀实现经 `shared/facepath`。

## CORS 跨域白名单

`[server.user].cors` / `[server.admin].cors`（仅 `origins` 一键；openapi 为机器面不走 Setup 链，不涉及）：

- 条目形如 `https://admin.example.com` 或 `https://*.example.com`（单层子域通配，见 `config.OriginMatcher`）。
- **prod fail-secure**：prod 且 `origins` 未配置 = 拒绝所有跨域请求（启动时 warn 一条）——要放开跨域必须显式配白名单；非 prod 环境全放行；无 `Origin` 头的请求（非 CORS 请求）不受白名单影响。
- 白名单每请求读当前配置——**支持热重载**。

## 登录限流

`[server.user].rate_limit` / `[server.admin].rate_limit`（登录防爆破两级限流，挂登录公开组）：

| 键 | 默认 | 语义 |
|---|---|---|
| `enabled` | `true` | `*bool`：缺省=开（安全默认），显式 `false` 才关；每请求读取，开关热更生效 |
| `ip_per_minute` | `10` | IP 维度每分钟限额（<=0 取默认） |
| `account_per_minute` | `5` | IP+账号维度每分钟限额（<=0 取默认） |

- 两级限流：IP 级总量兜底 + 账号级精限；body 无 `account` 字段/解析失败回退纯 IP 键（fail-safe，缺字段不构成限流旁路）。
- 内存令牌桶（ulule limiter）零 Redis 依赖——**多实例各自计数**，精确全局限流需 Redis 后续扩展。
- 超限响应 429：`{"error","retry_after"}` + `X-RateLimit-*` 头。
- 限额为挂载期定值（limiter 随实例构造）——**改限额需重启**；仅 `enabled` 开关热更生效。

## 管理端操作审计

`[server.admin].audit`（admin 端口操作审计；查询面 `GET /admin/audit/audits`，经管理端鉴权、启动态门控——`enabled=false` 时查询面不注册）：

| 键 | 默认 | 语义 |
|---|---|---|
| `enabled` | `false` | 默认关（用户裁定 2026-11-28），显式 `enabled = true` 才开；每请求读取，开关热更生效 |

- **迁移门控**：`audit_logs` 表所有权归 audit 模块（`modules/audit/migrate.go`，连接名经 `[modules.audit].db_connect` 缺省 platform）——启动时 `enabled=false`/未配置即不执行 AutoMigrate（全新库不建表）；**启用审计需重启**（迁移与查询面随启动态）。运行期热开 `enabled` 而表未建 → 写入失败走逐批 error 日志丢批路径（不 panic 不阻塞请求）。

- 行字段：Port/Method/Route（路由模式，404 回退原始路径）/Status/LatencyMs/IP/UA/身份（guard 注入；登录端点回退 body 的 `account`）/TraceID（trace 关闭时零值）/参数快照（BodyDigest）。探针（`/ping`、`/healthz`、`/readyz`、`/endpoint`）与 `/storage` 静态资源免记。
- 参数快照脱敏：GET 取 query、其余方法取 body（预读护栏：multipart 豁免退回 query；Content-Length 超 1MB 上限或未知即跳过预读——请求体原样到达 handler、快照退回 query）——body 形态与 CT 声明解耦（`{`/`[` 开头走 JSON 键扫描，其余 k=v 形态走键名脱敏路径，畸形 CT 不绕过键掩码）：敏感键（归一化包含匹配——键名小写、去 `_`/`-` 后含 `password`/`passwd`/`secret`/`token`/`authorization`/`apikey` 任一，或恰为 `key`；驼峰 `oldPassword`、`access_token` 等变体全命中）值掩 `****`，其余值 PII 掩码（手机号留前 3 后 4、身份证留前 4 后 4）；快照 ≤512 字节。
- 异步批量落库不阻塞请求（缓冲 1024、攒批 64 条或 500ms）——**容忍丢条**：缓冲满即丢弃（原子计数、每 256 次告警一条，首条即告警）；落库失败即丢批（逐批 error 日志、无计数），均不反压业务；强合规项目自行加密落库。

## 模块私有段

```toml
[modules.account]
db_connect = "platform"   # 模块使用的数据库连接名（默认 platform）
[modules.audit]           # 审计模块同款（audit_logs 表可迁独立库）
db_connect = "platform"
```

## 消费引擎

`[consumer].engine`：`redis`（默认）/ `kafka` / `httpsqs` / `rabbitmq`——由 queuer 运行器读取，
非法值启动报错不静默空转。

引擎构造经 `internal/server/queuer/engines.go` 注册表（平台唯一 wiring 点）。**所选
引擎的连接地址未配置时启动即报错**（如 engine=redis 而 `[consumer.redis].addr` 为
空——含「未登记任何该引擎消费者」的裸裁剪部署；此前静默跳过的行为已改为显式报错）。
不用某引擎的克隆者裁剪方式见 `docs/mq.md`「装配与裁剪」。

## pprof 调试服务

`[app].pprof_enabled`（默认 false）+ `[app].pprof_addr`（默认 127.0.0.1:6060）：
开启后本机可访问 `/debug/pprof/`，含 Go 1.27 的 `goroutineleak`
（永久阻塞 goroutine 检测）等运行期诊断端点。

## 链路追踪

`[app.trace]`（装配见 `internal/telemetry`；字段注释另见 `config.example.toml`）：

| 键 | 默认 | 语义 |
|---|---|---|
| `enabled` | `false` | 总开关：关闭 = 全局 noop（provider/propagator），零开销 |
| `otlp_endpoint` | `""` | OTLP collector 地址（`host:port`，`http://`/`https://` 前缀自动剥离）；`http://`（或无前缀）走明文（TLS 终结交由反代/collector 前置），`https://` 走 TLS（自签证书需系统信任或反代终结）；**空 = 不上报**，span 仍 recording，`trace_id`/`span_id` 仅进本地日志关联 |
| `sample_ratio` | 缺省 `0.0`（= 全丢弃），手写段必须显式设置；推荐 `1.0` | 采样率 0.0~1.0（越界收敛：0=全丢弃、1=全采样）；采样器为 `ParentBased + TraceIDRatioBased`——带远端父链的请求跟随父决策，本地根按比例 |
| `db_span` | `false` | GORM SQL span（`db <op>`，属性含 db.system/rows/elapsed） |
| `redis_span` | `false` | go-redis 命令 span（`redis <cmd>`） |

> **注意**：`[app.trace]` 段为手写新增时（存量部署升级场景），`sample_ratio` 缺省取 Go 零值 `0.0` 即全采样丢弃——`enabled=true` 后日志仍无 `trace_id` 多属此因，需显式配置 `sample_ratio=1.0`。`config.example.toml` 已显式写 `1.0`，照抄示例段则无此陷阱。

- **本段不支持热重载，改动需重启**：TracerProvider 采样器在装配期固化、运行期不可切换（enabled/采样率/endpoint 的增改都走重启）；`watch_config_enabled` 的整体替换对 trace 段无效（与 DB/Redis 连接同一口径，见「三个清理/监听开关的交互」）。
- 采样决策独立于上报：`otlp_endpoint` 为空时 span 照常 recording 并进日志/传播，仅不上报——本地关联（日志按 trace_id 聚合）不依赖 collector。
- 开启后：HTTP 端口入站提取 `traceparent`、响应头回写供调用方/网关串联；链内 `slog.*Context` 日志自动带 `trace_id`/`span_id`；MQ 生产按引擎口径传播（口径与陷阱见 `docs/notes.md`）；OTLP 不可达不阻塞启动（见 `docs/notes.md`）。

## 指标

`[app.metrics]`（装配见 `internal/telemetry`；字段注释另见 `config.example.toml`）：

| 键 | 默认 | 语义 |
|---|---|---|
| `enabled` | `false` | 总开关：关闭 = 维持 noop，零开销 |
| `otlp_endpoint` | `""` | OTLP collector 地址（`http://`/`https://` 前缀自动剥离，语义同 `[app.trace]`）；**空 = 不上报**；非空走周期导出（默认 60s 间隔，Shutdown 终末 flush） |
| `prom_addr` | `""`（未配置即空） | Prometheus 出口地址——**留空 = 不开启**（并非默认监听 6061）；`enabled=true` 且非空才监听，`/metrics` 渲染；示例值 `127.0.0.1:6061` 仅本机可达 |

- 双出口独立门控：OTLP 看 `otlp_endpoint` 非空、Prometheus 看 `prom_addr` 非空（总开关 `enabled=false` 时两者皆无）。
- **本段不支持热重载，改动需重启**：MeterProvider 装配期固化（与 `[app.trace]` 同口径）。
- 指标族并存：平台打点（HTTP `http.server.requests`/`http.server.request.duration`）与外部仓打点（`job.run.total{job_name,result}`（pkg，result 值域 success/error/panic）、`job.run.duration`/`job.run.retry`（pkg）、`<prefix>.consumer.messages{topic,group,outcome}` / `<prefix>.consumer.retries` / `<prefix>.consumer.dead_letters`（mq 仓，prefix=引擎名））经同一 otel 全局 MeterProvider 导出——Prometheus `/metrics` 同时渲染各族，OTLP 同理齐报。

## 多源配置

- **本地文件**：`storage/config/config.toml`
- **远程 URL**：`./main -conf=https://www.domain.com/app/config.toml`
- **自动复制**：`config.toml` 不存在时从 `config.example.toml` 自动复制

## 环境变量覆盖

优先级：环境变量 > 配置文件 > 默认值。

```bash
export TEST_CONFIG_PATH=/path/to/config.toml   # 指定配置文件路径（测试）
export APP_ENV=prod                             # 设置应用环境
```

## 三个清理/监听开关的交互

| 开关 | 作用 | 交互 |
|------|------|------|
| `app.clear_example_file` | 删除 `config.example.toml` | 独立生效 |
| `app.clear_config_file` | 删除 `config.toml` | 若同时开启 `watch_config_enabled` 则跳过删除 |
| `app.watch_config_enabled` | 监听配置**目录**（原子保存换 inode 不失效），热重载 | 热重载为原子整体替换（`config.Swap`），DB/Redis 连接等仍需重启 |

## 配置验证

```bash
./main -conf=config.toml -mode=user
```
