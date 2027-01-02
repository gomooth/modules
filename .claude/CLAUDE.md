# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this project.

## 项目概述

基于 Go 的**领域模块化单体** monorepo（Gin 框架）：平台层 + 业务模块（`modules/`），
支持多种运行形态（用户端/管理端/OpenAPI 三个端口、定时任务、消息消费者、后台 worker、一次性命令），
端口可同进程也可分进程部署（部署决策而非架构决策）。

## 常用命令

```bash
make build                    # 本地构建
make build:linux              # 构建Linux版本（UPX压缩）
make build:linux version=v1.0 # 指定版本号
make clean                    # 清理构建产物与测试二进制缓存（无 go 进程时顺带清编译残留）
make fmt                      # 格式化（goimports，pre-commit/CI gate 同款）
make fmt-check                # 格式门只检查（CI gate / pre-push / make gate 共用口径）
make test                     # 测试（缺省增量：未改包命中结果缓存回放，迭代快）
make test-full                # 全量闸门态测试（-count=1 禁缓存；提交前、收口、终审共用）
make test-short               # 轻档全量测试（-short 跳过重档；mooth 收尾同款；CI gate 经 make gate 同款）
make gate                     # 统一门：格式 → 全量静态检查 → 依赖授权 → 单测档闸门态；发版前必跑
make lint                     # 静态检查（缺省增量：只分析相对 HEAD 有变更的包；LINT_BASE=<分支> 对比分支）
make lint-full                # 全量静态检查门禁（golangci-lint 含 govet；pre-commit/CI gate 同款；首次运行需编译）
make license-check            # 依赖授权闸（mooth license-check 钉版；白名单 .mooth/license-allowlist，文件可选）
make vet                      # go vet（CI gate:windows 交叉编译门同款）
make hooks                    # 启用本地闸（pre-commit 四步 + pre-push 格式门；可选，一次性）
make gen:types                # 生成前端 TS 契约类型（tygo；可选）

./main                        # 启动所有服务（三端口+cron+consumer）
./main -mode=user             # 只启动用户端端口（:8000）
./main -mode=admin            # 只启动管理端端口（:8001）
./main -mode=openapi          # 只启动三方开放面（:8002）
./main -mode=cronjob          # 只启动定时任务
./main -mode=consumer         # 只启动消息消费者
./main -mode=worker           # 后台 worker（定时任务+消息消费，分进程部署的异步合一形态）
./main -mode=cmd -cmd.name=example-simple          # 执行一次性命令
./main -mode=cmd -cmd.name=example-simple -cmd.args=key1:value1
./main -version               # 查看版本

# 项目初始化与模块脚手架（独立仓 gomooth/mooth）
mooth init server-api                 # 从零初始化项目（克隆模板+立装自基线；空目录亦可、仓外命令）
mooth new-module <name> --faces user,admin,job
# 模块内追加（topic/任务/命令/迁移粒度；--engine 非 redis 时自动连带启用引擎接线：
# go get + engines.go 注册块 + tidy + 配置段，接线后 go build && go test 验证）
mooth add-consumer <name> --topic <topic> [--engine kafka] [--kafka-group <g>]
mooth add-producer <name> --topic <topic> [--engine kafka]
mooth add-job <name> --name <module.action> --spec "*/10 * * * *"
mooth add-cmd <name> --name <module:action>
mooth add-migration <name> --name <说明> [--model <Struct>]   # 追加具名版本化迁移（序号自动续）
# 模块退役/清单修复（remove 依赖非零会拒绝并列调用方；数据面不碰库）
mooth remove-module <name>            # 删整树+重生成清单（--dry-run 预演）
mooth add-module rbac                 # 从市场仓装成品模块（缺省最新发布版；详见 docs/module-market.md）
mooth upgrade-module rbac             # 升级已装市场模块（缺省升到最新发布版；判脏+失败恢复；判脏文件出路 --merge/--force）
mooth upgrade-template                # 升级模板平台（三方合并护本地修改；首跑自举建基线，详见 docs/upgrade-template.md）
mooth release-template --version X.Y.Z [--dry-run]   # 模板发版前校验链（九步全绿才打本地 tag，不推送；详见 docs/deployment.md「版本管理」）
mooth regen-manifest                  # 清单损坏/漂移修复（幂等可重跑）
# mooth 全量用法（全部命令、生成后收尾、验证闭环）见 .claude/skills/mooth/，AI 自动触发或 /mooth
# 配置
# 配置文件：storage/config/config.toml
# 远程配置：./main -conf=https://www.domain.com/app/config.toml（-conf-pubkey=<公钥文件> 开验签；-conf-allow-http 放行明文 http 并告警）
# 环境标识：-env 旗标 > 环境变量 <前缀>_APP_ENV > .env 的 <前缀>_APP_ENV（缺省前缀 QST）> [app].env；本地起步 -env=local，生产由 systemd/compose 传 -env=prod
# 热重载：app.watch_config_enabled
```

## 架构

```
cmd/server/        → 唯一入口（-mode 选运行形态）；装配经 modules 清单
modules/           → 领域模块（职责分工一级轴）
  account/         → 用户·角色·权限（平台自带）
    userapi/ adminapi/ openapi/   → 面（public，薄：面壳 main.go + 域子包 router+controller）
    adminapi/oidc/                → OIDC 统一身份认证登录域（身份源/绑定/回调，15 路由；[modules.account.oidc].enabled 门控缺省关、关闭态不挂路由不登记豁免）
    internal/{service,core?,model,dao,cache,attr,filter,ecode} → 模块私有
    internal/oidc/                → OIDC 协议客户端纯库包（Discovery/PKCE 授权地址/换票验签 + FakeClient 测试缝）
    internal/service/auth/session_admin.go → 管理面会话差异件单点（AdminSession/AdminLoginAllowed；面段消费方经此处取，面段互不 import）
    internal/middleware/          → 模块中间件（openapi/ 面专属：签名/鉴权；受保护路由缓存挂鉴权守卫链尾，用户端/管理端公开路由匿名缓存经 registry 面级件挂载；开放面面级件两件：限流归端口 openapiport 装配，幂等键经 registry 由 account 登记）
    facade.go      → IFacade 接口 + var Facade 单例 + 私有实现（跨模块唯一契约：只读查询 + 鉴权组合件工厂）
  audit/           → 操作审计（模块化范本：平台能力长成域——机制经 registry 面级件反转挂载，身份契约在 shared/audit；领域审计事件消费者落库 domain_audit_logs；领域审计查询/导出面（adminapi/domainaudit））
    adminapi/                       → 查询面（GET /admin/audit/audits 与 /domain-audits{,/facets,/export}，启动态门控）
    internal/{middleware,model,dao,filter,service} → 采集+异步落库/DDL 权威/查询
  system/          → 系统域（时间/版本等开放面与管理端系统能力；无表纯查询，无码零词条）
  example/         → 示例模块（脚手架范本）
  modules.go       → fwmod.IModule（framework/module 包）切片循环装配，Register + Release 双向闭环（mooth 独占维护，无人手工编辑）
internal/          → 平台层（零模块 import，守护测试强制；otel SDK 只进 internal/telemetry）
  bootstrap/ config/ database/ httpserver/ logger/ registry/(RESTFul 豁免登记) mqhelper/ secrets/ archtest/
  store/           → 平台持久化 store 子树（failedstore/langstore，gorm 不出平台）
  server/          → 端口与运行器子树（包独立：边界完整 + 管理聚合）
    userport/ adminport/ openapiport/ crontab/ queuer/
shared/            → 跨领域横切：lang(i18n 机制与通用词条)、health、ecode 通用码、facepath 端口前缀、audit 契约（身份/Actor/领域事件 Emit）、events 跨模块事件 topic（零 gorm）
storage/           → 配置/日志/静态资源
```

迁移所有权分布式：各模块经 `registry.RegisterMigration` 登记自己的
AutoMigrate（模型即 DDL 权威），平台 store 由 bootstrap 登记；
`global.MigrateData` 统一执行（auto_migrate 门控）。迁移禁建外键
（关联仅存 id 软引用），索引一律 gorm 自动命名（sqlite 索引名为库级全局）。
具名版本化迁移（可选）见 `docs/deployment.md`「版本化迁移」。

依赖方向：**装配层(cmd+modules 清单) → modules → shared → internal(平台)**。
核心规则（`internal/archtest` 守护测试强制）：平台零模块 import；模块间只准 import
对方 facade 根包；面间互不 import；能力包（internal/service/*）互不依赖；
业务包不依赖面。会话键空间按端口隔离（Redis DB：user=10/admin=11）。

## 文档（按需加载）

写代码前根据场景读取对应文档（索引见 `docs/README.md`）：

- 架构细节 → `docs/architecture.md`
- 配置参数 → `docs/configuration.md`
- 部署运维 → `docs/deployment.md`
- 安全/性能/注意事项 → `docs/notes.md`

## 编码规则（路径自动加载）

`.claude/rules/` 下的规则文件带 `paths:` frontmatter，编辑匹配路径的代码时自动注入上下文，无需手动读取；新增/修改规则时以各文件 frontmatter 为准。

## 快速开始

1. `cp storage/config/config.example.toml storage/config/config.toml`
2. 在同目录创建 `.env`（至少 `SECRET=<强随机串>` 与 `QST_APP_ENV=local`；密钥经变量引用注入，明文不进配置文件。新建项目用 `mooth init` 会自动生成）
3. 修改数据库连接等参数
4. `make build && ./main -env=local`（`.env` 已给 `QST_APP_ENV=local` 时直接 `./main`）
