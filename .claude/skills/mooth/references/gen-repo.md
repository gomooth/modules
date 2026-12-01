# gen-repo — 从 SQL 生成数据层五件套

从 SQL Schema 生成领域模块的数据层（model / dao / filter / attr / cache），落 `modules/<m>/internal/`。

## 命令形态

```bash
mooth gen-repo -m order -d platform -s ./schema.sql -t products
```

SQL 需先落文件（`--sql-content` 直接输入内容的场景亦可，但 AI 场景建议落临时文件走 `-s`）。

## 参数表

| 参数 | 简写 | 必填 | 说明 |
|------|------|------|------|
| `--module` | `-m` | 是 | 目标模块树名（须已由 new-module 创建） |
| `--db` | `-d` | 是 | 数据库名（SQL 多库时的分组键，如 `platform`） |
| `--table` | `-t` | 是 | 表名，逗号分隔 |
| `--sql` | `-s` | 是 | SQL Schema 文件路径 |
| `--sql-content` | | 否 | SQL 内容直接输入（此时不用 `-s`；AI 场景建议落临时文件走 `-s`） |
| `--overwrite` | | 否 | 覆盖已存在文件 |
| `--cache` | | 否 | 生成 cache 层（仅含过滤字段的表；无过滤字段时跳过并提示） |
| `--field-naming` | | 否 | `upper-abbr`（OrderID，默认）/ `lower-abbr`（OrderId） |

## 行为要点

- 产物已自动 gofmt；生成的文件名取单数（`products` → `product.go`）
- 五件套：`internal/model/<table>.go`（显式 `ID/CreatedAt/UpdatedAt/DeletedAt` 四字段，不嵌 gorm.Model）、`internal/dao/<table>.go`（`I<Table>` 接口 + `New<Table>()`，含 buildFilter 与 getSortMapping）、`internal/filter/<table>.go`（零值不筛选）、`internal/attr/<table>.go`（枚举时生成）、`internal/cache/<table>.go`（`--cache` 且有过滤字段时生成）
- SQL 无 `updated_at`/`deleted_at` 时模型仍显式四字段——AutoMigrate 会补列（含 DeletedAt 软删索引）；`bigint id` 按仓规映射 `uint` 主键
- `DECIMAL` → `decimal.Decimal`、`JSON` → `datatypes.JSON`（模板仓已声明依赖）
- 过滤字段判定：仅 `xx_id` 结尾字段与有索引的字段进 filter；无过滤字段的表不生成 filter/attr，产物保持可编译
- DAO 连接经模块 `dao.DBName()` 解析（`[modules.<m>].db_connect`，默认 `platform`——与 `-d` 一致时无需改配置）；db 不可用时构造即 panic-fast（连接名显性报错，不潜伏到首个请求）
- 枚举生成条件：`tinyint(2)` 字段 + 注释按 `状态: 0-正常, 1-禁用` 格式 → `attr/<table>.go`（自定义类型 + iota 常量 + `String()`）

## 生成后行为（命令内闭环）

**迁移自动登记**：五件套落盘后，mooth 自动改写 `modules/<m>/migrate.go`——解开
model import 注释（首个表）并在 `tables` 的 NOTE 锚前追加
`&model.<Table>{}: "<表注释>"`（注释取 SQL DDL 的 COMMENT）。幂等：`--overwrite`
重跑同表跳过已登记条目；锚缺失 → 报错给出应插入的行文本（复制即用）；
migrate.go 缺失（非 new-module 产物）→ 报错指路。

建表由 `[data].persistent.auto_migrate` 门控（示例配置默认 true）。

可选精修（repository-standard 要求）：枚举字段用 attr 业务类型——把 model 的 `Status int8` 改为 `Status attr.ProductStatus`。

验证：`go test ./... -short`（收尾 go build 已由 mooth 命令内建；archtest 含在测试套内）

## 错误与注意

- SQL 解析失败 → 检查语法；多行 SQL（真实导出格式）逐行解析，单行紧凑 SQL 仅解析首字段
- 文件已存在 → `--overwrite` 覆盖
- SQL 库名三种指定方式：`CREATE TABLE `platform`.`user`` 前缀 / `USE platform;` / 不指定（默认 platform）
- SQL 文件生成后可删（模型即 DDL 权威）
