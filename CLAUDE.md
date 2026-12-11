# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## 项目概述

基于 Go 的**领域模块化单体** monorepo 模板（Gin 框架）：平台层 + 业务模块（`modules/`），
支持多种运行形态（用户端/管理端/OpenAPI 三个端口、定时任务、消息消费者、一次性命令），
端口可同进程也可分进程部署（部署决策而非架构决策）。

## 常用命令

```bash
make build                    # 本地构建
make build:linux              # 构建Linux版本（UPX压缩）
make build:linux version=v1.0 # 指定版本号
make clean                    # 清理构建产物
make fmt                      # 格式化（goimports，pre-commit/CI gate 同款）
make vet                      # 静态检查（pre-commit/CI gate 同款）
make hooks                    # 启用 pre-commit 本地闸（可选，一次性）

./main                        # 启动所有服务（三端口+cron+consumer）
./main -mode=user             # 只启动用户端端口（:8000）
./main -mode=admin            # 只启动管理端端口（:8001）
./main -mode=openapi          # 只启动三方开放面（:8002）
./main -mode=cronjob          # 只启动定时任务
./main -mode=consumer         # 只启动消息消费者
./main -mode=cmd -cmd.name=example-simple          # 执行一次性命令
./main -mode=cmd -cmd.name=example-simple -cmd.args=key1:value1
./main -version               # 查看版本

# 新增业务模块（脚手架，独立仓 gomooth/mooth）
mooth new-module <name> --faces user,admin,job
# 模块内追加（topic/任务/命令粒度；--engine 非 redis 时自动连带启用引擎接线：
# go get + engines.go 注册块 + tidy + 配置段，接线后 go build && go test 验证）
mooth add-consumer <name> --topic <topic> [--engine kafka] [--kafka-group <g>]
mooth add-producer <name> --topic <topic> [--engine kafka]
mooth add-job <name> --name <module.action> --spec "*/10 * * * *"
mooth add-cmd <name> --name <module:action>
# 模块退役/清单修复（remove 依赖非零会拒绝并列调用方；数据面不碰库）
mooth remove-module <name>            # 删整树+重生成清单（--dry-run 预演）
mooth regen-manifest                  # 清单损坏/漂移修复（幂等可重跑）
# 发布市场模块（维护侧）：归并模块 CHANGELOG.md 未发布条目为版本节、
# 写 version 声明、打模块 tag（<name>/vX.Y.Z）；变更记录纪律——新条目
# 收进模块 CHANGELOG.md 的「## 未发布」节
mooth release-module <name> --bump major|minor|patch   # 语义化升版发布
mooth release-module <name> --version <X.Y.Z>          # 指定版本发布
# mooth 全量用法（全命令、生成后收尾、验证闭环）见 .claude/skills/mooth/，AI 自动触发或 /mooth
# 配置
# 配置文件：storage/config/config.toml
# 远程配置：./main -conf=https://www.domain.com/app/config.toml
# 热重载：app.watch_config_enabled
```

## 架构

```
cmd/server/        → 唯一入口（-mode 选运行形态）；装配经 modules 清单
modules/           → 领域模块（职责分工一级轴）
  account/         → 用户·角色·权限（模板自带）
    userapi/ adminapi/ openapi/   → 面（public，薄：面壳 main.go + 域子包 router+controller）
    internal/{service,core?,model,dao,cache,attr,filter,ecode} → 模块私有
    internal/middleware/          → 模块中间件（openapi/ 面专属：签名/鉴权；面级件限流/缓存归端口 openapiport 装配）
    facade.go      → IFacade 接口 + var Facade 单例 + 私有实现（跨模块唯一契约：只读查询 + 鉴权组合件工厂）
  audit/           → 操作审计（模块化范本：平台能力长成域——机制经 registry 面级件反转挂载，身份契约在 shared/audit）
    adminapi/                       → 查询面（GET /admin/audit/audits，启动态门控）
    internal/{middleware,model,dao,filter,service} → 采集+异步落库/DDL 权威/查询
  example/         → 示例模块（脚手架范本）
  modules.go       → fwmod.IModule（framework/module 包）切片循环装配，Register + Release 双向闭环（mooth 独占维护，无人手工编辑）
internal/          → 平台层（零模块 import，守护测试强制；otel SDK 只进 internal/telemetry）
  bootstrap/ config/ database/ httpserver/ logger/ registry/ mqhelper/ archtest/
  store/           → 平台持久化 store 子树（failedstore/langstore，gorm 不出平台）
  server/          → 端口与运行器子树（包独立：边界完整 + 管理聚合）
    userport/ adminport/ openapiport/ crontab/ queuer/
shared/            → 跨领域横切：lang(i18n 机制与通用词条)、health、ecode 通用码、facepath 端口前缀、audit 身份契约（零 gorm）
storage/           → 配置/日志/静态资源
```

迁移所有权分布式：各模块经 `registry.RegisterMigration` 登记自己的
AutoMigrate（模型即 DDL 权威），平台 store 由 bootstrap 登记；
`global.MigrateData` 统一执行（auto_migrate 门控）。迁移禁建外键
（关联仅存 id 软引用），索引一律 gorm 自动命名（sqlite 索引名为库级全局）。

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
2. 修改数据库连接等参数
3. `make build && ./main`
