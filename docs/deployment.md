# 部署指南

## 部署

构建与运行命令见 `CLAUDE.md`「常用命令」与「快速开始」。本文只记录部署形态相关的配置：进程托管、容器化、健康检查、生产清单、CI 接入与版本管理。

环境要求：Go 1.27+，MySQL 5.7+ 或 SQLite3 或 PostgreSQL，Redis 6.0+（可选）。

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
Environment="APP_ENV=prod"

[Install]
WantedBy=multi-user.target
```

分进程部署（运维决策，代码结构不变）：

```ini
ExecStart=/opt/server-api/main -mode=user     # 用户端实例
ExecStart=/opt/server-api/main -mode=admin    # 管理端实例（仅内网暴露）
ExecStart=/opt/server-api/main -mode=openapi  # 三方开放面实例
```

## Docker 部署

```dockerfile
FROM alpine:latest
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY .dist/main .
COPY storage/config/config.toml ./storage/config/
RUN mkdir -p storage/logs && \
    addgroup -g 1000 app && adduser -u 1000 -G app -s /bin/sh -D app
USER app
EXPOSE 8000 8001 8002
CMD ["./main", "-mode=all"]
```

```bash
docker build -t server-api:latest .
docker run -d --name server-api \
  -p 8000:8000 -p 8001:8001 -p 8002:8002 \
  -v ./storage/config:/app/storage/config \
  -v ./storage/logs:/app/storage/logs \
  server-api:latest
```

## 健康检查

```bash
curl http://localhost:8000/ping       # 简单 pong 响应（每个端口都挂载）
curl http://localhost:8000/healthz    # 存活探针
curl http://localhost:8000/readyz     # 就绪探针（检查 DB/Redis/系统资源）
curl http://localhost:8001/ping       # 管理端
curl http://localhost:8002/ping       # 三方开放面
```

## 端口隔离与 URL 约定

URL 形态 = `[<端口段>/]<模块段>/<资源>`：**模块段恒存在**（模块命名空间是归属与防撞边界）；端口段有无由各端口的**隔离模式**决定（`[server.<port>].isolation`，改后需重启——路由挂载是启动期动作，不参与热重载）：

| 模式 | 取值 | URL 形态 | 部署拓扑 |
|------|------|---------|---------|
| 目录隔离 | `path`（admin/user 缺省） | `/admin/account/auth/tokens` | 同域名，反向代理按首段路由三端口 |
| 域名隔离 | `domain`（openapi 缺省） | `account/systems`（无端口段） | 每端口独立域名（如 `open.example.com`），按 Host 路由 |

目录隔离的反向代理示例（同域名按前缀分流）：

```nginx
location /admin/    { proxy_pass http://127.0.0.1:8001; }   # 管理端（仅内网暴露）
location /user/     { proxy_pass http://127.0.0.1:8000; }   # 用户端
location /openapi/  { proxy_pass http://127.0.0.1:8002; }   # 三方开放面（域名隔离时无需前缀分流）
```

**模式统一切换**：改 `[server.<port>].isolation` 一个值 + 重启，该端口全部面原子迁移（前缀经 `shared/facepath` 助手求值，生成代码与手写面共用同一实现）。取值非法（非 `path`/`domain`）启动期报错。

**模式切换检查单**（切换前逐项核对）：

- 路径键控的中间件配置（如 HTTP 缓存的路由规则键）以前缀匹配——域名模式下端口无公共前缀，此类配置需随之调整
- 网关/反向代理的路由规则（前缀分流 ↔ Host 分流）
- 前端调用方的路径常量

## 生产环境清单

- [ ] 修改 `app.secret` 为强随机字符串
- [ ] 修改 `app.admin.password`
- [ ] 设置 `app.clear_example_file=true`
- [ ] 日志级别设为 `info`
- [ ] 通过反向代理配置 HTTPS
- [ ] 只开放必要端口（8000/8001/8002；管理端仅内网）
- [ ] 使用非 root 用户运行应用

## CI 接入

CI 只依赖 Makefile 这一可移植命令层（任一平台 runner 直调），平台差异只落在薄壳配置上。命令与 CGO 口径：

| 用途 | 命令 | CGO 口径 |
|------|------|----------|
| 测试 | `make test`（或 `go vet ./...` + `go test ./... -count=1`） | `CGO_ENABLED=1`（gorm sqlite(mattn) 行为测试需 CGO） |
| 构建 | `make build`（镜像产物走 `make build:linux`） | `CGO_ENABLED=0`（镜像 make build:linux 的 CGO=0 路径） |

模板自带 `.gitlab-ci.yml`（GitLab 克隆即用），三段门禁：gate（fmt/import 双空 + vet + `go test -short` 单测档，零设施；与 `.githooks/pre-commit` 本地闸逐一同款）→ test（redis service + `cp config.ci.toml config.toml` + `make test` 全量）→ golangci-lint（分诊期 `allow_failure` 报告不阻断）。GitLab services 经服务主机名 `redis:6379` 可达（127.0.0.1 不通），test job 拷 CI 配置后统一改写地址。其他平台（GitHub/CODING/Gitee/Gitea/Jenkins 等）照上表自建薄壳。

## 版本管理

```bash
git tag -a v1.0.0 -m "Release version 1.0.0"
git push origin v1.0.0
./main -version               # 查看版本
```
