# add-consumer / add-producer / add-job / add-cmd / add-migration

给既有模块按 **topic / 任务 / 命令 / 迁移粒度**追加资产（模块须已由 new-module 创建，
含 `internal/core`）。不重建模块树、不动 `modules/modules.go` 清单。

**必须传全参数**：五命令缺省会进 huh 交互式询问，AI 会挂死（与 new-module 等
同规则）。topic 只能含小写字母数字与 `. _ -`。

## add-consumer（追加消费者）

```bash
mooth add-consumer <module> --topic demo.events
mooth add-consumer order --topic order.created --engine kafka --kafka-group order-recorder
```

| 参数 | 说明 |
|------|------|
| `--topic` | 消费 topic（如 `demo.events`，转 `<topic_snake>.go` 文件名） |
| `--engine` | `redis`（缺省）/ `kafka` / `httpsqs` / `rabbitmq` |
| `--kafka-group` | kafka 消费者组（需 `--engine kafka`——名即规则，仅 kafka 有效） |

生成物：

- 面 `consumer/<topic_snake>.go`：引擎无关 handler（`mq.IHandler`）
- `internal/core` 词汇表 topic 常量（已存在则复用）
- 模块根 `Register()` 方法的 `RegisterConsumer` 登记（`Engine/Topic/Group/Handle`，
  插消费者 NOTE 锚之前）

**`--engine` 非 redis 时连带启用**（模板仓未接线该引擎时）：`go get` 驱动仓 +
`internal/server/queuer/engines.go` 消费/生产两个注册块 + `go mod tidy` + 两个
config 文件（`config.toml`/`config.example.toml`）追加引擎配置段。**只接线不切
引擎**——`[consumer].engine` / `[producer].engine` 是部署决策，需自行修改。

**接线归属登记**：连带启用与「引擎已接线、只是新模块也要用」两种情况，都会把当前
模块登记为该引擎接线的使用方——`.mooth/engines.toml` 记下「引擎 → 模块」
（该文件由 mooth 独占维护，需随项目入库）。模块退役时若它是某引擎登记的最后一个
使用方，`remove-module` 自动拆除该引擎的接线（注册块与配置段、`go mod tidy`）；
仍有其他模块使用则接线保留。

幂等：handler 文件已存在即报错拒绝（不覆盖）；模块已引用 `core.Topic<Pascal>`
则跳过登记插入（不重复）。

## add-producer（追加生产者发送函数）

```bash
mooth add-producer <module> --topic demo.events [--engine kafka]
```

参数同 add-consumer（无 `--kafka-group`）。生成物：`internal/core/producer.go` 的
`Publish<Pascal>(ctx, data)` 薄发送函数（经 `mqhelper.GetProducer()`）+ 词汇表
topic 常量（已存在复用）。生产端**无 Register 登记**——引擎选择归 `[producer]`
配置（显式必填）。`--engine` 连带启用同 add-consumer。

幂等：发送函数已存在则跳过（幂等零写入，不报错）。

## add-job（追加定时任务）

```bash
mooth add-job <module> --name demo.cleanup --spec "*/10 * * * *"
```

| 参数 | 说明 |
|------|------|
| `--name` | 任务名 `模块.动作`（小写字母数字与点、至少两段） |
| `--spec` | cron 表达式（非空即可，语法运行期 crontab 报错兜底） |

生成物：`internal/core/<name_snake>.go` 任务函数（`Run<Pascal>(ctx) error` 骨架，
TODO 待补业务）+ `Register()` 方法的 `RegisterJob` 登记（`Name/Spec/Run`，插任务
NOTE 锚之前）。

幂等：任务函数文件已存在即报错拒绝；模块已有 `Name: "<name>"` 登记则跳过插入
——孤儿路径，命令输出附「新生成的 Run 函数未被接线」提示，需核验既有登记的
Run 字段。

## add-cmd（追加一次性命令）

```bash
mooth add-cmd <module> --name demo:export
```

| 参数 | 说明 |
|------|------|
| `--name` | 命令名 `模块:动作` 或 `模块-动作`（小写字母数字与 `: - _`） |

生成物：`internal/core/<name_snake>.go` 命令体函数（`Run<Pascal>(ctx, args)`
骨架，`-cmd.args` 以 `map[string]string` 透传）+ `Register()` 方法的 `RegisterCommand`
登记（Run 闭包委托 core，插命令 NOTE 锚之前）。

幂等：命令体文件已存在即报错拒绝；模块已有同名 `Name: "<name>"` 登记则跳过插入
——孤儿路径，命令输出附「新生成的 Run 函数未被接线」提示，需核验既有登记的
Run 字段。

## add-migration（追加具名版本化迁移）

mooth add-migration <module> --name <说明> [--model <Struct>] [--comment <表注释>] [--checksum <值>] [--allow-template-module]

| 参数 | 说明 |
|------|------|
| `--name` | 说明段（snake_case，如 `add_status_index`）；全名 `NNNN_<module>_<说明>`，NNNN 按模块内既有具名迁移的最大序号自动续 |
| `--model` | 结构体名（须在 `modules/<m>/internal/model/*.go` 声明）：Up 体生成 `database.AutoMigrateWithComment` 真实体并解开 model import |
| `--comment` | 配合 `--model` 的表注释，缺省用结构体名 |
| `--checksum` | 缺省当日 `YYYYMMDD`；维护模板自带模块时显式传模板版本号 |
| `--allow-template-module` | 维护者路径：放行模板自带模块（account/audit/system） |

生成物（均在 `modules/<m>/migrate.go`，与 `modules/audit/migrate.go` 范本同形）：首条迁移把
`registerMigration` 改造为双轨——基线闭包原样保留，其后追加 `[]registry.Migration` 切片循环
（`Name/Up/DBConnect/Checksum`，`// NOTE: 新迁移在此登记` 锚）并补 `log/slog`、`gorm.io/gorm`
import；Up 函数追加文件尾（缺省骨架 `return database.ErrMigrationSkipped`：补齐业务前不记账、不执行；`--model` 为 AutoMigrate 体）。第二条起只插锚前 +
追加 Up 函数。

守卫（全部先于写盘）：模块缺 `migrate.go` → 指路 new-module；模板不含具名迁移能力（registry 无
`RegisterMigrationVersioned`）→ 指路 upgrade-template；模板自带模块缺省拒绝（规则「所有权」段）；
市场模块（`.mooth-install.toml` / `.mooth-module.toml` 在位）拒绝；同说明已登记 → 拒绝不续号
（forward-only）；全名跨模块重名 → 拒绝；Up 函数名冲突 → 拒绝。

幂等：同说明重跑拒绝（不续号、不覆盖）；改造只做一次（切片循环已在位即跳过）。`--model` 的结构体
未在基线 `tables` 登记时输出提示（基线登记归 gen-repo，命令不动基线 map）。

## 生成后收尾与验证

```bash
go test ./... -short   # 收尾 build 与 vet 已由 mooth 命令内建，AI 只补 test
```

- 五命令产物无手工收尾步骤（登记/常量/锚点全自动）；add-migration 缺省骨架须补齐业务并
  删除哨兵行（`--model` 体可直接用）；add-job / add-cmd 孤儿路径除外（见上，核验既有登记）
- 接线非 redis 引擎后，模板的**默认形态锚**测试会红（`queuer` 的
  `TestNonRedisEnginesNotWiredByDefault`、example 模块的 `TestRedisConsumerOnly`
  ——断言模板默认 redis-only 形态）。这是预期信号：克隆者按需调整或删除
  这两个默认形态用例，不代表接线出错
