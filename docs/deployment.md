# 部署指南

## 部署

构建与运行命令见 `.claude/CLAUDE.md`「常用命令」与「快速开始」。本文只记录部署形态相关的配置：进程托管、容器化、健康检查、生产清单、CI 接入与版本管理。

环境要求：Go 1.27+；数据库 SQLite3（开箱，仅开发联调）、MySQL 5.7+、PostgreSQL 14+（后两者为生产选项，均经迁移入口在真实实例上实测）；Redis 6.0+（可选）。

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
ExecStart=/opt/server-api/main -mode=all
Restart=always
RestartSec=3
# 环境标识（prod/local/test）经配置 [app].env 设定——本模板不读 APP_ENV 环境变量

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

主形态：仓库根自带 `Dockerfile`（多阶段构建——builder 装 gcc/musl-dev 以 CGO 构建，默认 sqlite 可用；内置 GOPROXY 镜像加速国内拉取；产物 upx 压缩）：

```bash
docker build -t server-api:latest .

docker run -d --name server-api \
  -p 8000:8000 -p 8001:8001 -p 8002:8002 \
  -v $(pwd)/storage/config:/app/config \
  -v $(pwd)/storage/logs:/app/storage/logs \
  server-api:latest
```

- **首次运行前先 `cp storage/config/config.example.toml storage/config/config.toml`**——容器内 `-conf` 为显式路径，不触发缺省时的自动复制（守护测试：`TestGetConfigFilenameExplicitMissingNoCopy`）
- 配置文件挂载点为 `/app/config`（容器内 `ENV CONF=config/config.toml`；`ENV MODE` 可覆盖运行形态，如 `-e MODE=user`）
- 容器以非 root 用户（uid 65530）运行：挂载目录需对该用户可读；写 sqlite/日志的目录需可写
- 默认 sqlite 落容器内 `/app/storage/db`——需持久化则挂卷，或生产切 MySQL 5.7+ / PostgreSQL 14+

**简变体警告**：若使用「`COPY .dist/main`」形态的自写 Dockerfile（复制 `make build:linux` 产物），该产物为 **CGO_ENABLED=0** 构建——默认 sqlite 配置运行期报错（mattn 驱动 !cgo stub），仅在生产已切 MySQL/PostgreSQL（14+）时可用；详见 `docs/notes.md`「make build:linux 产物 sqlite 不可用」（未守护）。

## 数据库方言

三种数据库经同一迁移入口建表（模型即 DDL 权威）：SQLite3（开箱，仅开发联调）、MySQL 5.7+、PostgreSQL 14+（守护测试：`TestAutoMigratePostgreSQLTableAndComments`、`TestAutoMigratePostgreSQLUpdatedAtTrigger`、`TestAutoMigratePostgreSQLAlignsSequence`、`TestAutoMigrateAddsOnUpdateForMySQL`）。换库前须知晓的行为差异：

| 行为 | SQLite3 | MySQL（缺省排序规则） | PostgreSQL 14+ |
|---|---|---|---|
| 字符串等值比较与 `LIKE` 是否区分大小写 | `=` 区分；`LIKE` 对 ASCII 不区分 | 不区分 | 区分 |
| 变长列超长写入 | 不校验，原样存入 | 严格模式报错，非严格模式静默截断 | 报错（SQLSTATE 22001），同一条语句整批失败 |
| `updated_at` 自动刷新（非 gorm 写入） | 无，仅 gorm 写入路径维护 | `ON UPDATE CURRENT_TIMESTAMP` | `BEFORE UPDATE` 触发器（迁移自动创建） |

- **账号大小写**：`Admin` 与 `admin` 在 MySQL 缺省排序规则下是同一个账号，在 PostgreSQL 与 SQLite3 上是两个账号。从 MySQL 迁到 PostgreSQL 前，先确认库里没有仅大小写不同的重复账号（未守护）。
- **PostgreSQL 版本下限 14**：`updated_at` 触发器经 `CREATE OR REPLACE TRIGGER` 幂等重建，14 之前的版本启动迁移即报语法错。
- **PostgreSQL 自增序列**：显式指定主键的写入（如种子管理员的固定主键 1）不推进自增序列。迁移收尾会把各表序列对齐到当前最大 id，启动钩子里的种子在写入后也会对齐；业务代码自行显式写主键时，写后调用 `database.AlignSequence`（未守护）。
- **PostgreSQL 触发器取事务开始时间**：`updated_at` 触发器用 `CURRENT_TIMESTAMP`（事务开始时间），同一事务内先后两次写入不会推进 `updated_at`；需要语句级时间的行为请在应用层显式写入。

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
- **种子与迁移**：每个实例启动都会执行，幂等设计允许多实例双跑（守护测试：`TestAccountMigrationRegisteredAndRunnable`）——双跑幂等语义（未守护）

### 配置注意点

- 两组实例的配置各自独立文件（`-conf` 指定），数据库连接指向同一库；会话/缓存共享的 Redis 地址必须一致
- `app.watch_config` 热重载在两组各自独立生效——共享段（如 Redis 连接）改动需两组同步后各自重载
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

## 生产环境清单

- [ ] 修改 `app.secret` 为强随机字符串
- [ ] 修改 `app.admin.password`
- [ ] 设置 `app.clear_example_file=true`
- [ ] 日志级别设为 `info`
- [ ] 通过反向代理配置 HTTPS
- [ ] 数据库：sqlite 仅开发联调；生产使用 MySQL 5.7+ 或 PostgreSQL 14+（或 CGO=1 自建镜像）
- [ ] 只开放必要端口（8000/8001/8002；管理端仅内网）
- [ ] 使用非 root 用户运行应用
- [ ] 日志采集兜底：容器/systemd 部署时同时采集 stderr（`docker logs` / journald）——配置加载之前的启动 panic 仅落 stderr（详见下节）

## 日志采集兜底

服务 panic 与运行期错误按 `docs/notes.md`「panic 日志采集与错误感知」落文件日志（`storage/logs/`），文件日志是采集主通道。**stderr 仍需兜底采集**，覆盖两类仅 stderr 可见的场景：

- **配置加载之前的启动失败**：panic 与致命错误发生在日志器初始化前，结构上无法落文件（`main` 顶层兜底会尝试经 slog 落一条，但仅对日志器就绪后的 panic 生效）。
- **进程裸崩溃**：业务自建 goroutine 的 panic、Go 运行时致命错误（如并发 map 写）直接终止进程，输出只有 stderr 与非零退出码。

Docker 部署 `docker logs` 默认合并 stdout/stderr，无需额外配置；systemd 部署 `StandardError=journal`（或 `inherit`）后经 journald 采集。容器重启策略（`restart: unless-stopped` / `Restart=on-failure`）配合非零退出码可对裸崩溃形态自愈重启。

## CI 接入

CI 只依赖 Makefile 这一可移植命令层（任一平台 runner 直调），平台差异只落在薄壳配置上。命令与 CGO 口径：

| 用途 | 命令 | CGO 口径 |
|------|------|----------|
| 测试 | `make test`（或 `go vet ./...` + `go test ./... -count=1`） | `CGO_ENABLED=1`（gorm sqlite(mattn) 行为测试需 CGO） |
| 构建 | 本地 `make build`（CGO 随宿主）；CI build job 裸 `go build ./cmd/server`；镜像产物走 `make build:linux` | CI build 与 make build:linux 均 `CGO_ENABLED=0` |

模板自带 `.gitlab-ci.yml`（GitLab 克隆即用），五 job：gate（fmt/import 双空 + vet + `go test -short` 单测档，零设施；与 `.githooks/pre-commit` 本地闸逐一同款）→ test（redis service + `cp config.ci.toml config.toml` + `make test` 全量）→ test:postgres（手动触发：PostgreSQL 与 redis 两个 service，拷 CI 配置后改写地址并把数据库连接切到 PostgreSQL，跑 `make test` 全量）→ golangci-lint（分诊期 `allow_failure` 报告不阻断）→ build（裸 `go build ./cmd/server`，`CGO_ENABLED=0`——版本变量注入待接 CI 侧传参，`docker build --build-arg VERSION=vX.Y` 可带版本）。GitLab services 经服务主机名 `redis:6379` 可达（127.0.0.1 不通），test 与 test:postgres 两个 job 拷 CI 配置后统一改写地址。其他平台（GitHub/CODING/Gitee/Gitea/Jenkins 等）照上表自建薄壳。

## 版本管理

```bash
git tag -a v1.0.0 -m "Release version 1.0.0"
git push origin v1.0.0
./main -version               # 查看版本
```
