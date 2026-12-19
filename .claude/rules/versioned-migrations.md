---
paths:
  - "/modules/*/migrate*.go"
  - "/modules/*/migrations/**"
  - "/internal/database/migrat*.go"
  - "/internal/global/database.go"
  - "/internal/registry/registry.go"
  - "/internal/bootstrap/migrations*.go"
---

# 版本化迁移规则

迁移两轨并存，执行序具名在前、基线在后（`global.MigrateData`，auto_migrate 门控）；机制全貌见 `docs/deployment.md`「版本化迁移」。

## 两轨分工

- **基线闭包**（`registry.RegisterMigration`）：模型对齐——AutoMigrate 每次启动幂等跑，模型演进自动跟上（缺省形态，如 account）。
- **具名版本化**（`registry.RegisterMigrationVersioned`）：一次性动作——一次性 DDL / 数据回填 / 启动态门控建表（Up 返回 `database.ErrMigrationSkipped` 即本次跳过、不记账不报错，下次启动重新参与判定）。forward-only，账本 `schema_migrations` 留痕、仅执行一次。范本 `modules/audit/migrate.go`。

## 命名惯例

`序号_所有者_说明`（如 `0001_audit_baseline`）：序号按模块各起、同一模块内只用一次（新表/索引一律追加新编号，不回填既有迁移）；全局唯一靠全名（重名登记报 `registry.ErrDuplicateMigration`）；执行序靠登记序。`Checksum` 约定：模板自带模块填引入它的模板版本号，项目模块填引入日期（`mooth add-migration` 缺省当日 `YYYYMMDD`）。

## 所有权

表的所有者登记自己的迁移（分布式，与基线同一原则）：模板自带模块（account/audit/system）的迁移由模板维护，**项目不得在模板自带模块目录登记具名迁移**——升级会覆盖；项目扩展数据落自有模块（`mooth new-module`），在其 `migrate.go` 登记。自有模块追加具名迁移用 `mooth add-migration <module> --name <说明>`（生成物与本文件范本同形）。

## 纪律

- 已应用的迁移不改：账本按名判定「已应用」，内容变必须改 `Checksum`——账本已记非空且与代码不等时启动报 `database.ErrMigrationChecksumMismatch`（fail-loud 交人工裁决），schema 演进一律另登新迁移名。
- `Up` 须幂等：MySQL（DDL 隐式提交）为至少一次语义，单连接池退化形态可能重跑。
- PostgreSQL 建议连接池 `max_open ≥ 2`：迁移全程固定单连接持咨询锁，基线闭包另取一条连接；单连接池退化不加锁直跑（启动日志告警）。
- 禁外键、索引 gorm 自动命名、可移植 tag——沿 [repository-standard.md](repository-standard.md)「数据库设计约定」；登记错误（空名/缺 Up/重名）返回 error 不中断装配，登记处告警点名迁移名。
