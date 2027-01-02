# 部署指南

## 部署

构建与运行命令见 `.claude/CLAUDE.md`「常用命令」与「快速开始」。本文只记录部署形态相关的配置：进程托管、容器化、健康检查、生产清单、CI 接入与版本管理。

环境要求：Go 1.27+；数据库 SQLite3（开箱，仅开发联调）、MySQL 5.7+、PostgreSQL 18+（后两者为生产选项，均经迁移入口在真实实例上实测）；Redis 6.0+（可选）。

## Systemd 服务配置

```ini
# /etc/systemd/system/server-api.service
[Unit]
Description=Server API Service
After=network.target mysql.service redis.service

[Service]
Type=simple
User=www
Group=www
WorkingDirectory=/opt/server-api
ExecStart=/opt/server-api/main -mode=all -env=prod
Restart=always
RestartSec=3
# 环境标识优先级：-env 旗标 > 环境变量 <前缀>_APP_ENV > .env 的 <前缀>_APP_ENV > 配置 [app].env
# （前缀缺省 QST，即 QST_APP_ENV；前缀可经 QST_ENV_PREFIX 换名）——前三者都未给时读配置
# [app].env，未识别取值按生产形态处理并告警

[Install]
WantedBy=multi-user.target
```

分进程部署（运维决策，代码结构不变）：

```ini
ExecStart=/opt/server-api/main -mode=user     # 用户端实例
ExecStart=/opt/server-api/main -mode=admin    # 管理端实例（仅内网暴露）
ExecStart=/opt/server-api/main -mode=openapi  # 三方开放面实例
ExecStart=/opt/server-api/main -mode=worker   # 后台任务实例（定时任务+消息消费合一）
```

运行形态 `-mode`：`all`（缺省，全部）/ `user` / `admin` / `openapi` / `cronjob`（别名 `cron`/`job`）/ `consumer` / `worker`（cronjob+consumer 合跑）/ `cmd`（别名 `command`，一次性命令）。模块可登记「形态作用域启动钩子」：只属于某一形态的启动职责（如常驻同步器只随 api 进程）经 `registry.RegisterBootHookScoped` 按形态登记，其余进程不执行；全形态都要跑的启动职责仍走普通启动钩子。形态名区分大小写（`ALL`、`Worker` 非法值启动即报，与装配 switch 的 fatal 同语义）。

## Docker 部署

主形态：仓库根自带 `Dockerfile`（多阶段构建——纯 Go（CGO_ENABLED=0）构建，sqlite 开箱可用；内置 GOPROXY 镜像加速国内拉取；产物 upx 压缩）：

```bash
docker build -t server-api:latest .

docker run -d --name server-api \
  -p 8000:8000 -p 8001:8001 -p 8002:8002 \
  -v $(pwd)/storage/config:/app/config \
  -v $(pwd)/storage/logs:/app/storage/logs \
  server-api:latest
```

- **首次运行前先 `cp storage/config/config.example.toml storage/config/config.toml`**——配置文件缺失即启动报错（容器内 `-conf` 为显式路径，缺省路径同口径，守护测试：`TestGetConfigFilenameExplicitMissingNoCopy`）
- 配置文件挂载点为 `/app/config`，目录须含 `config.toml` 与 `.env`（`${VAR}` 变量引用的回退变量源，见 `docs/configuration.md`「变量引用」）；容器内 `ENV CONF=config/config.toml`；`ENV MODE` 可覆盖运行形态（如 `-e MODE=user`）；`ENV ENV` 给环境标识、镜像缺省 `prod`，经 CMD `-env=${ENV}` 传给进程（如 `-e ENV=local`）
- 容器以非 root 用户（uid 65530）运行：挂载目录需对该用户可读；写 sqlite/日志的目录需可写
- 默认 sqlite 落容器内 `/app/storage/db`——需持久化则挂卷，或生产切 MySQL 5.7+ / PostgreSQL 18+

`make build:linux` 产物为 `CGO_ENABLED=0` 构建，sqlite 驱动为纯 Go 实现、默认配置可直接运行。

## 数据库方言

三种数据库经同一迁移入口建表（模型即 DDL 权威）：SQLite3（开箱，仅开发联调）、MySQL 5.7+、PostgreSQL 18+（守护测试：`TestAutoMigratePostgreSQLTableAndComments`、`TestAutoMigratePostgreSQLUpdatedAtTrigger`、`TestAutoMigratePostgreSQLAlignsSequence`、`TestAutoMigrateAddsOnUpdateForMySQL`）。换库前须知晓的行为差异：

| 行为 | SQLite3 | MySQL（缺省排序规则） | PostgreSQL 18+ |
|---|---|---|---|
| 字符串等值比较与 `LIKE` 是否区分大小写 | `=` 区分；`LIKE` 对 ASCII 不区分 | 不区分 | 区分 |
| 变长列超长写入 | 不校验，原样存入 | 严格模式报错，非严格模式静默截断 | 报错（SQLSTATE 22001），同一条语句整批失败 |
| `updated_at` 自动刷新 | 无，仅 gorm 写入路径维护 | `ON UPDATE CURRENT_TIMESTAMP` | `BEFORE UPDATE` 触发器（迁移自动创建） |

- **账号大小写**：`Admin` 与 `admin` 在 MySQL 缺省排序规则下是同一个账号，在 PostgreSQL 与 SQLite3 上是两个账号。从 MySQL 迁到 PostgreSQL 前，先确认库里没有仅大小写不同的重复账号（未守护）。
- **PostgreSQL 版本下限 18**：支持下限 18（实测矩阵只覆盖 18+）；`updated_at` 触发器经 `CREATE OR REPLACE TRIGGER` 幂等重建——技术上要求 14+，更早版本启动迁移即报语法错；14–17 不再列入支持与实测矩阵。
- **PostgreSQL 自增序列**：显式指定主键的写入（如种子管理员的固定主键 1）不推进自增序列。迁移收尾会把各表序列对齐到当前最大 id，启动钩子里的种子在写入后也会对齐；业务代码自行显式写主键时，写后调用 `database.AlignSequence`（未守护）。
- **PostgreSQL 触发器取事务开始时间**：`updated_at` 触发器用 `CURRENT_TIMESTAMP`（事务开始时间），同一事务内先后两次写入不会推进 `updated_at`；需要语句级时间的行为请在应用层显式写入。
- **gorm 跳过 `updated_at` 的写法同样被库层刷新**：gorm 的 `UpdateColumns`/`UpdateColumn`/`Select` 跳过 `updated_at` 的写法在 MySQL/PostgreSQL 同样被库层刷新；显式写回旧值也不保留（触发器无法区分未赋值与写回旧值）。需要语义化时间戳（最近探测时间等）另立列，不要复用 `updated_at`。（守护测试：`TestAutoMigratePostgreSQLUpdatedAtTriggerCoversGormSkipPaths`）
- **PostgreSQL 语句缓存**：PostgreSQL 下连接池缺省按 SQL 文本 Prepare 并缓存语句（接线在 `framework/dbmanager`，模板不另设）——同库其他连接执行 DDL 改变行类型（增删列、改列型；`SELECT *` 展开的列集/列序随之变化）后，已缓存语句重执行报 `SQLSTATE 0A000: cached plan must not change result type`，不自动恢复；SQLite 档免疫（无服务端语句缓存）（未守护）。

## 版本化迁移

基线闭包（每次启动都跑的幂等 AutoMigrate）之外，模板另提供**具名版本化迁移**（两轨并存，启动期先跑具名、再跑基线，同受 `auto_migrate` 门控）：每条迁移有全局唯一名字，应用账本 `schema_migrations` 留痕（恒在 platform 连接），仅在账本无记录时执行一次，不提供回滚——适合一次性 DDL、数据回填与启动态门控建表（范本 `modules/audit/migrate.go`）。迁移可声明目标连接：执行前按目标连接分组，全部连接名先于任何迁移解析（取不到即启动报错，不留下部分应用的库），应用记录恒写 platform（守护测试：`TestMigrateDataRunsVersionedBeforeBaselines`、`TestMigrateDataResolvesAllConnectsBeforeRunning`）。

- **forward-only**：已应用的迁移不重跑、不回填——schema 演进一律追加新名字的迁移（命名惯例 `序号_所有者_说明`，序号按模块各起，全名全局唯一，重名登记报错）（守护测试：`TestMigratorRunAppliesOnceAndSkipsOnRerun`）。
- **并发互斥**：多进程可能同时启动迁移。PostgreSQL 取会话级咨询锁串行化（两键形态：常量 + 当前 schema 哈希派生——同库不同 schema 互不干扰、同 schema 多进程互斥；等待上限 60 秒，超时报 `ErrMigrationLockWaitTimeout` 交重启策略重试；解锁失败或未释放任何锁即丢弃该连接，防会话锁残留）；其余方言无会话锁，靠「先记后跑」的认领行抢执行权——后到者撞名即跳过、Up 不重复执行（守护测试：`TestMigratorWithLockSerializesOnPostgres`、`TestMigratorConcurrentRunsApplyOncePostgres`、`TestMigratorLockWaitTimesOutPostgres`）。机制所用 PostgreSQL 特性（两键咨询锁、`ON CONFLICT DO NOTHING`）均在环境要求的 18+ 范围内，无额外版本要求。
- **门控建表**：迁移是否执行取决于启动态时（如审计关闭时不建表），Up 返回（或包裹）`database.ErrMigrationSkipped`——事务化方言（postgres/sqlite）本次回滚，MySQL 的 DDL 隐式提交不回滚（重开重跑依赖 Up 幂等）；均不记账、不报错，开启后重启自动补建（守护测试：`TestMigratorRunSkippedLeavesNoRecordAndReparticipates`）。
- **MySQL 至少一次**：MySQL DDL 隐式提交，执行与应用记录不能同事务——Up 先行提交、记录随后提交；记录提交失败时 Up 已生效而未留痕，下次启动重跑（未守护）。**所有 `Up` 必须幂等**。
- **checksum fail-loud**：`Migration.Checksum` 可选（模板自带模块填引入它的模板版本号，项目模块填引入日期）；账本已记非空 checksum 且与代码不等时启动报 `ErrMigrationChecksumMismatch` 中止、交人工裁决——静默跳过会让变更后的内容永不执行，静默重跑又违背「仅执行一次」（守护测试：`TestMigratorRunChecksumMismatchFails`）。
- **连接池建议**：PostgreSQL 建议 `max_open ≥ 2`（迁移全程固定单连接持锁，基线闭包另取一条连接执行）；单连接池退化——具名迁移改「先跑后记」、基线闭包不加锁直跑，均记告警提示调整配置（守护测试：`TestMigratorWithLockSingleConnectionPoolFallsBackOnPostgres`）。
- **所有权**：与基线闭包同一分布式原则——表的所有者登记自己的迁移；模板自带模块的迁移名固定，项目扩展数据落自有模块登记（登记 API、命名惯例与纪律见 `.claude/rules/versioned-migrations.md`）。自有模块追加具名迁移用 `mooth add-migration <module> --name <说明>`。
- **升级注意**：自具名迁移引入之前的模板版本升级的已建库，audit 三条迁移名固定（`0001_audit_baseline` / `0002_audit_domain_logs` / `0003_audit_domain_created_at_index`，已存在的表幂等空跑并补记账）；审计门控缺省关，开启后重启补建 `domain_audit_logs` 与 created_at 索引（未守护）。

## 健康检查

```bash
curl http://localhost:8000/ping       # 简单 pong 响应（每个端口都挂载）
curl http://localhost:8000/healthz    # 存活探针
curl http://localhost:8000/readyz     # 就绪探针（检查 DB/Redis/系统资源）
curl http://localhost:8001/ping       # 管理端
curl http://localhost:8002/ping       # 三方开放面
```

探针族与就绪判定语义（守护测试：`TestPing`、`TestLiveness`、`TestRegisterProbes`、`TestDetermineOverallStatus_AllOK`、`TestDetermineOverallStatus_WithFail`、`TestReadiness_DBDisabled`、`TestCheckAllDBs_Disabled`）。

`/endpoint` 是请求回显调试端点，仅在非生产环境挂载（守护测试：`TestEndpointRouteAbsentInProd`）。

## 安全响应头

三端口的基础中间件链都在 Recovery 之后挂 `SecurityHeaders`（`internal/httpserver/security_headers.go`）；用户端与管理端链上它位于 CORS 之外层——跨域预检（OPTIONS）应答由 CORS 中间件直接写出并中止后续处理，安全头须在它之前设置（守护测试：`TestSetupMiddlewareChainShape`、`TestOpenAPIMiddlewareChainShape`、`TestSecurityHeadersOnJSONAndPreflight`）。

中间件对 JSON、预检与静态文件应答都加三个头（守护测试：`TestSecurityHeadersOnJSONAndPreflight`、`TestSecurityHeadersOnStaticFile`）；三端口经全局链挂载，`/storage` 静态文件（用户端与管理端挂载）与各面路由注册在全局链之后，因而同样覆盖（未守护——挂载序）：

| 响应头 | 取值 | 作用 |
|---|---|---|
| `X-Content-Type-Options` | `nosniff` | 禁止浏览器按其他类型解析响应 |
| `X-Frame-Options` | `DENY` | 禁止页面被嵌入框架页 |
| `Content-Security-Policy` | `default-src 'none'; frame-ancestors 'none'` | 接口响应不加载任何资源；静态目录上万一出现带脚本的 HTML 或 SVG，脚本也不执行 |

`Strict-Transport-Security` 不由后端设置：TLS 终结在反向代理，该头由代理层在配置 HTTPS 时添加（未守护——代理层配置，仓内无测试面）。

## 端口隔离与 URL 约定

URL 形态 = `[<端口段>/]<模块段>/<资源>`：**模块段恒存在**（模块命名空间是归属与防撞边界）；端口段有无由各端口的**隔离模式**决定（`[server.<port>].isolation`，改后需重启——路由挂载是启动期动作，不参与热重载（未守护））（守护测试：`TestRoutePrefixFollowsIsolation`、`TestPrefixPathOverride`、`TestPrefixDomainOverride`、`TestPrefixUnknownPort`）：

| 模式 | 取值 | URL 形态 | 部署拓扑 |
|------|------|---------|---------|
| 目录隔离 | `path`（admin/user 缺省） | `/admin/account/auth/tokens` | 同域名，反向代理按首段路由三端口 |
| 域名隔离 | `domain`（openapi 缺省） | `system/times/current`（无端口段） | 每端口独立域名（如 `open.example.com`），按 Host 路由 |

目录隔离的反向代理示例（同域名按前缀分流）：

```nginx
location /admin/    { proxy_pass http://127.0.0.1:8001; }   # 管理端（仅内网暴露）
location /user/     { proxy_pass http://127.0.0.1:8000; }   # 用户端
location /openapi/  { proxy_pass http://127.0.0.1:8002; }   # 三方开放面（域名隔离时无需前缀分流）
```

事件流（SSE）所在的 location 须关闭代理缓冲——`proxy_buffering off;`（`pkg/http/sse` 已带 `X-Accel-Buffering: no` 响应头，nginx 缺省尊重该头；配了 `proxy_ignore_headers` 的部署须显式关），否则反代会攒帧、客户端收不到实时推送。

**模式统一切换**：改 `[server.<port>].isolation` 一个值 + 重启，该端口全部面原子迁移（前缀经 `shared/facepath` 助手求值，生成代码与手写面共用同一实现）。取值非法（非 `path`/`domain`）启动期报错（守护测试：`TestValidate_IsolationIllegalValue`、`TestIsolationPorts`、`TestServerIsolation`）。

**模式切换检查单**（切换前逐项核对）：

- HTTP 缓存规则的 `path` 是路由模板（gin FullPath）：目录隔离下带端口段（`/user/account/users/:id`），域名隔离下无端口段（`/account/users/:id`）——切换隔离模式须同步改规则（语义见 `docs/configuration.md`「HTTP 缓存」）
- 网关/反向代理的路由规则（前缀分流 ↔ Host 分流）
- 前端调用方的路径常量

## 读写分离部署（分实例组分流）

当登录/管理流量与读流量需要**独立扩容**时（读写分离），无需改任何代码——上文分进程能力加上负载均衡层的路径分流即可组成读写分离拓扑。这是向微服务演进的中间形态：写操作集中到「写实例组」、读流量由「读实例组」承载，两组共用同一数据库与 Redis，功能语义与单进程完全一致。

### 实例编成

| 实例组 | 进程 | 承载流量 |
|---|---|---|
| 写实例组 | `-mode=user` 实例（LB 仅放行登录路径） | 用户端登录（`/user/account/auth/*`） |
| | `-mode=admin` 实例（仅内网暴露） | 管理端全量（:8001） |
| 读实例组 | `-mode=user` 实例 | 用户端业务流量 |
| | `-mode=openapi` 实例 | 三方开放面 |
| 异步 | `-mode=cronjob`、`-mode=consumer` 各一份 | 定时任务 / 消息消费 |

### 跨实例机制（为什么成立）

- **无状态会话（默认）**：access token 自包含（JWT），任一实例可独立验签；登出只吊销刷新凭证——刷新凭证的吊销经共享 Redis 全局生效，已签发的 access 在到期前各实例照常验签放行——残留窗口上限即 `[app].access_token_ttl` 加验签宽限（30 秒）（`[app].access_token_ttl` 默认 30 分钟）（未守护——跨实例部署语义经冒烟实证，非仓内测试锚）
- **有状态会话**（`app.session_mode = "stateful"`）：会话存共享 Redis（按端口隔离键空间 user=DB10 / admin=DB11（守护测试：`TestSessionStorePortIsolation`））——登录实例签发的凭证在其他实例同样可用，登出后所有实例立即可见（未守护——跨实例生效属部署拓扑）
- **种子与迁移**：每个实例启动都会执行，幂等设计允许多实例双跑（守护测试：`TestAccountMigrationRegisteredAndRunnable`）——双跑幂等语义（未守护）；PostgreSQL 下多实例滚动升级存在窗口：先升级的实例跑完迁移后，尚未重启的实例池内已缓存语句在窗口内重执行即散发 `SQLSTATE 0A000`（机制见上文「数据库方言」），重启后自愈；单实例无窗口（迁移在 HTTP 服务之前跑完）；建议先让一组实例完成迁移与重启再升级另一组，或窗口内对 0A000 做重试（未守护——窗口为跨实例部署态）

### 配置注意点

- 两组实例的配置各自独立文件（`-conf` 指定），数据库连接指向同一库；会话/缓存共享的 Redis 地址必须一致
- `app.watch_config_enabled` 热重载在两组各自独立生效——共享段（如 Redis 连接）属不可热段，改动会拒绝重载并要求重启，两组须同步后各自重启
- 会话键空间按端口隔离与实例编成无关，读写分离不改变该约定

### 负载均衡分流示例

nginx 在用户端端口按路径分实例组（登录路径指写组、其余指读组）：

```nginx
upstream write_user { server 10.0.0.11:8000; }   # 写实例组（user 登录）
upstream read_user  { server 10.0.0.21:8000; }   # 读实例组（user 业务）
server {
    listen 8000;
    location /user/account/auth/ { proxy_pass http://write_user; }
    location /                    { proxy_pass http://read_user; }
}
```

### 残余风险与防护

读实例上的写端点（登录等）依然存活——路由失误或绕过 LB 直连时，写流量会落到读实例（功能仍正确：所有实例共用库与会话；被打破的是容量与流量治理预期）。防护纪律：

- LB 健康检查限定探针端点（`/healthz`），不探测业务写端点
- 写实例组独立网络段/安全组；管理端 :8001 仅内网（生产清单既有条目）
- 需要彻底从读实例裁掉写端点时属代码级拆分（模块装配变体），另行立项，不在部署形态范畴

## 远程配置：签名与轮询

主配置可放配置中心，启动命令换成远程 URL（配置语义见 `docs/configuration.md`「远程配置」）：

```bash
./main -conf=https://cfg.example.com/app/config.toml -conf-pubkey=/opt/server-api/config.pub
```

### 签发与发布（配置中心侧）

ed25519 签名钥对，私钥留在签发机（不入仓、不进配置中心）：

```bash
openssl genpkey -algorithm ed25519 -out config.key                                        # 私钥
openssl pkey -in config.key -pubout -out config.pub                                       # 公钥（PEM）
openssl pkeyutl -sign -inkey config.key -rawin -in config.toml | base64 > config.toml.sig # 签名
```

运维口径：

- **`.sig` 与配置同 URL 发布**：进程拉取 `config.toml` 后自动拉取路径加 `.sig` 的签名文件（查询串原样保留、`.sig` 插在查询串之前）。签名对象是配置**原始字节**——签发用哪份文件，发布侧就原样发布那份；配置在发布链路被改写（换行转换、重新格式化）即验签失败。签名文件为 base64 标准编码的 64 字节 ed25519 签名（上述管道即此形态）
- **改配置 = 改签名一起发**：只更新 `config.toml` 不同步 `.sig`，验签失败保留旧配置（启动期直接拒绝启动）；`openssl pkeyutl` 须带 `-rawin`（ed25519 要求原始数据输入，OpenSSL 3.x 语义）
- **公钥下发部署机**：`config.pub` 拷到各实例（如 `/opt/server-api/config.pub`），经 `-conf-pubkey` 挂载；也接受 base64 裸 32 字节形态。不给公钥进程仍能跑，但启动 WARN 验签关闭——生产不建议
- **`.sig` 与公钥文件单行或折行均可**：进程解码前移除全部 ASCII 空白——GNU `base64` 缺省按 76 列折行不影响验签（macOS 的 `base64` 缺省不折行，两系签发产物通用），手工编辑引入的空格与 Tab 同样容忍（守护测试：`TestPullAcceptsFoldedBase64Signature`）

### 轮询与手动重载（部署机侧）

- **轮询**：`[app].config_poll_interval` 整数秒，缺省 60、显式 0 关闭、改后需重启；条件请求（ETag/Last-Modified）无变化不打满带宽。拉取失败保留旧配置并 WARN，连续失败 3 次起升级 error——配置中心不可达时业务进程不受阻，告警走日志
- **手动重载**：`kill -HUP <pid>` 触发一次拉取+重载（无变更静默）；配置中心发布后不想等下个轮询周期可用。日志锚点 `config reload triggered by SIGHUP` / `config reloaded`
- **多实例各自拉取**：无集中推送，各实例按自身周期拉取，发布后存在最长一个轮询间隔的收敛窗口；要求全组同时生效的变更（如会话密钥轮换）用 SIGHUP 逐实例触发或滚动重启
- **密钥不进配置中心**：远程只提供主文件——环境覆盖层与 `.env`（`SECRET` 等变量取值）仍在各实例本地；`.env` 权限 0600 的生产清单条目不因远程配置而豁免

systemd 挂载示例（其余段同「Systemd 服务配置」）：

```ini
ExecStart=/opt/server-api/main -mode=all -env=prod -conf=https://cfg.example.com/app/config.toml -conf-pubkey=/opt/server-api/config.pub
ExecReload=/bin/kill -HUP $MAINPID
```

`systemctl reload <unit>` 即触发一次重拉重载（远程模式拉取成功即无条件重载，无变化静默）；多实例各自触发。

## 生产环境清单

- [ ] 修改 `app.secret` 为强随机字符串（经 `.env` 的 `SECRET` 注入，不写进配置文件入仓）
- [ ] 修改 `app.admin.password`（经 `.env` 的 `ADMIN_PASSWORD` 注入）
- [ ] 以 `-env=prod` 启动（或环境变量 `QST_APP_ENV=prod`）——环境标识见 `docs/configuration.md`「变量引用」
- [ ] `.env` 权限收紧为 0600（持有密钥与密码，仅运行用户可读；不入版本库）
- [ ] 日志级别设为 `info`
- [ ] 通过反向代理配置 HTTPS
- [ ] 数据库：sqlite 仅开发联调；生产使用 MySQL 5.7+ 或 PostgreSQL 18+
- [ ] compose `image:`、Dockerfile `FROM`、CI 服务镜像一律钉明确版本（行为敏感钉完整版本、补丁无感钉 major.minor），不用 `latest` 或浮动引用
- [ ] 只开放必要端口（8000/8001/8002；管理端仅内网）
- [ ] 使用非 root 用户运行应用
- [ ] 日志采集兜底：容器/systemd 部署时同时采集 stderr（`docker logs` / journald）——配置加载之前的启动 panic 仅落 stderr（详见下节）
- [ ] 云日志：采集器与进程内直写二选一，见「云日志接入」

## 云日志接入

日志上云两条路径，**同一份日志二选一**（进程内直写 `[app.log.ship]` 开启后，不要再对同一份日志另挂采集器上云——双份入库）：

### 路径 A：采集器（零代码）

进程照常本地输出，云端用现成采集器收：

- **k8s（TKE/ACK 等）**：`[app.log]` 配 `stdout_only = true` + `format = "json"`——只写控制台、JSON 行，集群 stdout 采集组件选 JSON 解析模式即可；
- **VM / compose**：维持文件输出（`format = "json"` 便于解析），Loglistener / Logtail 等按 `storage/logs/<形态>/*.log` 采集。

### 路径 B：进程内 OTLP 直写（`[app.log.ship]`）

进程经 OTLP/HTTP 把 slog 记录直推云厂商接入点（配置键语义见 `docs/configuration.md`「日志」）；密钥一律经 `.env` / 环境变量注入（变量引用），明文不进配置文件。停机时尾批自动 flush，无需额外动作；控量靠 `[app.log.ship].level`、`http_log_only_error` 与本地 `level`。两类失败可见性分口径：队列满丢最旧的「丢弃记录」告警经 otel 内部 logger 落 **stderr**；导出失败经 otel 错误处理器记 `otel error` 行进**应用日志**（落文件、`stdout_only` 形态落控制台）且**只落本地、不再入上云队列**——错误行节奏分两类：仅 HTTP 429/502/503/504 属可重试失败，按退避窗口重试（5 秒起、封顶 30 秒、1 分钟后放弃）、约每分钟一条；连接级失败（连接拒绝、DNS 解析失败、TLS 握手错）**不重试**、随批量导出缺省节奏约每秒一条——故障期排障看本地日志即可，队列里始终只有真实记录、恢复后的尾批不受影响。路径 B 开启后 stderr 兜底采集（见下节）仍要保留。

**腾讯云 CLS**（官方 OpenTelemetry 接入说明为准）：

```toml
[app.log.ship]
enabled = true
# 公网 <region>.cls.tencentcs.com / 内网 <region>.cls.tencentyun.com（无前缀即 HTTPS）
endpoint = "${CLS_ENDPOINT}"
level = "info"
headers = { Authorization = "${CLS_AUTH}", topic_id = "${CLS_TOPIC_ID}" }
```

`.env` 侧：`CLS_ENDPOINT=<region>.cls.tencentcs.com`、`CLS_AUTH=Basic base64(SecretId:SecretKey)`、`CLS_TOPIC_ID=<日志主题 ID>`（Basic 凭证为 SecretId:SecretKey 的 base64 编码）。注意 `topic_id` 的地域须与 endpoint 地域一致，否则报 topic not found。

**阿里云 SLS**：官方 OpenTelemetry 接入说明中**直传只覆盖 Traces/Metrics**，日志无 Go OTLP/HTTP 直传接入点与鉴权头配方——路径 B 经 **OpenTelemetry Collector Contrib 一跳**：进程 `[app.log.ship]` 指向 collector 的 4318 口，collector 用 `alibabacloud_logservice` 导出器写 SLS（配置 Project 接入地址、project/logstore 与只具写权限的 RAM AccessKey，官方接入说明的 Collector Contrib 配置块含现成 logs pipeline）。模板不内置 SLS 原生 provider；采集器路径（路径 A）同样可行。

## 日志采集兜底

服务 panic 与运行期错误按 `docs/notes.md`「panic 日志采集与错误感知」落文件日志（`storage/logs/`），文件日志是采集主通道。**stderr 仍需兜底采集**——云日志直写（`[app.log.ship]`）开启时也不例外：otel 内部告警与日志器就位之前的启动 panic 不走 ship，只可见于 stderr。覆盖两类仅 stderr 可见的场景：

- **配置加载之前的启动失败**：panic 与致命错误发生在日志器初始化前，结构上无法落文件（`main` 顶层兜底会尝试经 slog 落一条，但仅对日志器就绪后的 panic 生效）。
- **进程裸崩溃**：业务自建 goroutine 的 panic、Go 运行时致命错误（如并发 map 写）直接终止进程，输出只有 stderr 与非零退出码。

Docker 部署 `docker logs` 默认合并 stdout/stderr，无需额外配置；systemd 部署 `StandardError=journal`（或 `inherit`）后经 journald 采集。容器重启策略（`restart: unless-stopped` / `Restart=on-failure`）配合非零退出码可对裸崩溃形态自愈重启。

## CI 接入

CI 只依赖 Makefile 这一可移植命令层（任一平台 runner 直调），平台差异只落在薄壳配置上。命令与 CGO 口径：

| 用途 | 命令 | CGO 口径 |
|------|------|----------|
| 门禁与单测档 | `make gate` | `CGO_ENABLED=0`（纯 Go 工具链，单测档不连库） |
| 构建 | 本地 `make build`（CGO 随宿主）；CI build job 裸 `go build ./cmd/server`；镜像产物走 `make build:linux` | CI build 与 make build:linux 均 `CGO_ENABLED=0` |

自 v0.5.9 起全链路无 CGO。

模板自带 `.gitlab-ci.yml`（GitLab 克隆即用），三 job：gate（`go install goimports` + `make gate`（fmt-check → lint-full → license-check → 单测档闸门态 `-count=1`，口径全在 Makefile；依赖授权步经 `go run github.com/gomooth/mooth@<钉版>` 调 mooth 实现——走 goproxy.cn，新 tag 收录延迟时 `GOPROXY=direct GONOSUMDB=github.com/gomooth`）；`GOCACHE`/`GOMODCACHE` 落 `.dist/` 经 GitLab cache 复用（键取 `go.sum` + `Makefile`）；golangci-lint（含 govet）经 `make lint-full` 以 `go run` 用镜像 Go 构建而非官方 lint 镜像——后者 Go 版本落后于本仓 toolchain，报告只有 typecheck 噪音；版本在 Makefile `GOLANGCI_VERSION` 单点）→ gate:windows（与 gate 并行的交叉编译门：`GOOS=windows CGO_ENABLED=0 go vet ./...`，一次覆盖 Windows 无 POSIX 信号面与非 cgo 构建两个维度）→ build（裸 `go build ./cmd/server`，`CGO_ENABLED=0`——版本变量注入待接 CI 侧传参，`docker build --build-arg VERSION=vX.Y` 可带版本）。CI 的 test 范围 = 单测档 `go test -short`，不连任何 DB/Redis、零 service；方言档（sqlite / PG）回归由本地 `make test-full`（PG 档经 `PG_TEST_DSN`）覆盖。下游注意：照抄模板 CI 形态的项目，`test` / `test:postgres` 两 job 的退役是 CI 行为变更，自行同步。其他平台（GitHub/CODING/Gitee/Gitea/Jenkins 等）照上表自建薄壳：同样只依赖 Makefile，不需要配置文件。

testhelper 的程序化置位机制（本地重档用——CI 已零 service，不再消费这些变量）保持不变：重档测试不复制、不改写任何配置文件（仓库只跟踪 example 配置，守护测试：`TestOnlyExampleConfigTracked`），基础设施差异由 testhelper 在配置加载之后、数据库初始化之前程序化置位进内存态配置（`-short` 单测档不触发）——启用档位随 `SetupOptions` 写入，按 `WithRedis/WithCache/WithLocker` 程序化开启 redis/cache/locker（守护测试：`TestSetupInfraOverridesEnableTriad`）；`TEST_REDIS_ADDR` 去首尾空白后写六处 redis 段地址（`[data.redis]` 含 `[[data.redis.connects]]` 具名连接、`[data.cache.redis]`、`[data.locker.redis]`、`[consumer.redis]`、`[producer.redis]`，守护测试：`TestSetupInfraOverridesRedisAddrFromEnv`）；凭证加密密钥与 JWT 密钥（`[app].secret`）在配置留空时注入固定测试值、非空保持原值（取值公开、非生产秘密，守护测试：`TestSetupInfraOverridesInjectsTestEncryptionKey`、`TestSetupInfraOverridesInjectsTestJWTSecret`）；`PG_TEST_DSN` 把名为 `platform` 的连接切到 PostgreSQL，配置没有该连接名则报错（守护测试：`TestSetupInfraOverridesPostgresFromEnv`、`TestSetupInfraOverridesPostgresRequiresPlatformConnect`）。配置文件发现：本地 `config.toml` 存在时用它（本地 `make test-full` 即此形态），fresh clone 尚无该文件时锚定 `config.example.toml`（sqlite 开箱配置）。需要知道 Redis 不可达时的失败形态：重档包整包跳过且退出码 0——环境变量写错（`TEST_REDIS_ADDR` 缺失或拼错）不会以失败暴露，重档用例静默缺席。通过包数对此无鉴别力（跳过的包同样打印 ok）；首次接入或调整环境变量后，以 `make test-full 2>&1 | grep -c 'setup failed'` 为 0 核对。

## 版本管理

模板发版固定四步（在模板仓根执行；mooth 与模板版本配套性由命令前置对拍把关）：

1. **变更记录转版本节**：`CHANGELOG.md` 顶部「未发布」节转成 `## vX.Y.Z（YYYY-MM-DD）`，
   作为独立提交随功能合入 main 并推送（第 2 步的「与上游同步」校验要求本地领先为零——
   分支未推即跑预演必红）。
2. **预演**：`mooth release-template --version X.Y.Z --dry-run`——九步校验链
   （模板仓形态 → 工作树干净 → 与上游同步 → 版本推导 → 变更记录对齐 → 目标 tag
   本地远端均不存在 → 公开仓卫生 → 统一门 `make gate` → 确有变更）全过才放行；
   预演零写盘（仅 `git fetch` 对拍上游）。
3. **实发**：`mooth release-template --version X.Y.Z`——同一条链再跑一遍，通过后
   打本地附注 tag（`vX.Y.Z`，首行 `Release vX.Y.Z`、正文取变更记录首节标题）。
4. **推送 tag**：`git push origin vX.Y.Z`（分支已在第 1 步推送；pre-push 格式门随推送自动过）。

mooth 不代推送；CHANGELOG 转版本节是合入前的独立提交，工具只核对结果。
`--bump patch|minor|major` 可按变更分级自动推导目标版本（与 `--version` 互斥；
首个版本必须显式 `--version`）。校验链细节见 mooth 仓 `docs/release-template.md`。

```bash
./main -version               # 查看版本
```
