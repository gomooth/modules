---
name: mooth
description: 何时使用：要用 mooth 脚手架在本仓生成代码——新建领域模块（new-module）、给既有模块补面（add-face）、面内生成业务域 API（gen-api）、从 SQL 生成数据层五件套（gen-repo）、模块内追加消费者/生产者/定时任务/一次性命令（add-consumer/add-producer/add-job/add-cmd、具名版本化迁移（add-migration，序号自动续），--engine 非 redis 连带启用引擎接线）、模块退役删除（remove-module）、装配清单重生成（regen-manifest）、市场成品模块安装与升级（add-module/upgrade-module）、模板平台升级（upgrade-template）、模板发版前校验（release-template）；或要从零初始化一个基于本模板的新项目（init，仓外命令——在模板仓之外执行）。触发词：脚手架、代码生成、新模块、加面/补面、生成 API、生成 dao/model、加消费者、加生产者、加任务、加命令、加迁移、版本化迁移、具名迁移、删模块、删掉重来、模块退役、修清单、清单损坏、装模块、升级模块、升级模板、发版、打 tag、发布模板、release、市场模块、初始化项目、起新项目、从模板建项目、mooth、体检、doctor、版本漂移、mooth 报错、许可证、license-check、依赖授权。
---

# mooth 脚手架使用

mooth 是本模板配套的代码生成 CLI（独立仓 gomooth/mooth，与模板
`TEMPLATE_LAYOUT_V6` 配套）。本技能回答：选哪条命令、怎么调、生成后必做什么、
怎么验证。参数与行为细节按命令读 `references/`。

## 调用约定（AI/脚本）

- **一律带 `--no-interactive`**：非交互环境缺参直接报错并给出完整可粘贴命令示例，
  不进 huh 交互表单（挂死风险零）。
- **`mooth init` 是唯一的仓外命令**：在模板仓之外执行（无前置对拍、无必填参——
  空目录形态即 `mooth init`，不须 `--no-interactive`）；目标目录须为空，编译自检
  已内置、无生成后收尾。
- **上手与排障第一步 `mooth doctor`**（模板仓根执行，只读零写入；依赖许可证检查在列；`--json` 输出
  稳定 schema 供机器消费）：版本配套 / config 完整性 / 引擎接线 / 编译一次看清，
  fail 时退出码 1。
- **版本配套权威源 = 仓根 `.mooth/layout`**（`TEMPLATE_LAYOUT_V6`）：mooth 每条
  命令前置对拍，漂移在第一秒硬报错并给重装指令；收尾自动依次 `go build ./...`
  与 `go vet ./...`（失败不回滚、指路 doctor）。

## 决策流

| 需求 | 命令 |
|------|------|
| 从零起新项目（仓外命令，本仓尚不存在时） | `mooth init <目录>`（空目录亦可；不携带模板 CHANGELOG；`--tag` 钉版、`--branch` 走分支、`--source` 离线；详见 references/init.md） |
| 新领域（新模块树） | `mooth new-module <n> --faces user,admin` |
| 既有模块加面 | `mooth add-face <n> --face consumer` |
| 模块加消费者（topic 级） | `mooth add-consumer <m> --topic <topic> [--engine kafka] [--kafka-group <g>]` |
| 模块加生产发送函数（topic 级） | `mooth add-producer <m> --topic <topic> [--engine kafka]` |
| 模块加定时任务 | `mooth add-job <m> --name <m>.<action> --spec "<cron>"` |
| 模块加一次性命令 | `mooth add-cmd <m> --name <m>:<action>` |
| 模块加具名版本化迁移 | `mooth add-migration <m> --name <说明> [--model <Struct>]` |
| 面内加业务域（增删改查 API） | `mooth gen-api -c user -m <m> -d <d> -e all` |
| 有表结构 SQL，要 model/dao/filter/attr/cache | `mooth gen-repo -m <m> -d platform -s <f> -t <t>` |
| 复合任务（有表结构要 API） | **先 `gen-repo` 后 `gen-api`**（数据先行——service 实现时 model/dao 已在位） |
| 装市场成品模块（如 rbac） | `mooth add-module <name>`（缺省最新发布版；特征闸防装出编译红的工程；详见 docs/module-market.md） |
| 升级已装市场模块 | `mooth upgrade-module <name>`（缺省升到最新发布版；树干净才动；脏树出路 `--merge`/`--force`；破坏性变更拒绝；详见 docs/module-market.md） |
| 删掉模块（试错重来/退役） | `mooth remove-module <m>`（先跑 `--dry-run` 看预演更稳） |
| 清单损坏/漂移，修复 modules/modules.go | `mooth regen-manifest`（幂等，可安全重跑） |
| 维护者在模板仓根发版 | `mooth release-template --version X.Y.Z`（先 `--dry-run` 九步全过再实发；Claude 只跑 `--dry-run`，push 由维护者执行；详见 docs/deployment.md「版本管理」） |
| 依赖授权检查 / 体检许可证项 | `mooth license-check [--json]`（Go 模块根执行；扫构建图模块根 LICENSE，白名单内置默认集、追加/显式登记在 `.mooth/license-allowlist`；拒绝退出 1——详见 `mooth/docs/license-check.md`） |
| 改既有业务逻辑 | **不用 mooth**——直接编辑模块代码 |

## 模块退役与清单修复

- `remove-module <m>`：AST 级外围依赖扫描 → 删 `modules/<m>/` 整树 → 重生成清单。
  依赖非零拒绝删除并列出调用方（先解除引用再退役）；`--dry-run` 预演零写入。
  数据面不碰库：已建表残留需自行 drop；ecode 号段随删除自动释放（README 声明随树消失）。
  引擎接线处置：退役模块是某引擎登记的最后一个使用方时，连带拆除该引擎接线
  （归属记录在 `.mooth/engines.toml`，随项目入库；还有其他使用方则接线保留）。
  上手期试错场景推荐「--dry-run 看一眼 → 真删 → new-module 同名重来」。
- `regen-manifest`：无参数。任何时候可安全重跑；remove 后清单重生成失败时
  （如剩余模块恰为 V3 形态），它就是修复入口——两命令互为救生索。

注：新模块的路由前缀与登录态守卫**开箱即用**：面壳前缀经 `facepath.Prefix("<端口>", "<模块>")`（端口隔离模式运行时决定，URL 形态 `[<端口段>/]<模块段>/<资源>`）；面壳自带公开组 `public`（无 guard）与受保护组 `protected := router.Group(facepath.Prefix(...), account.Facade.UserGuard()...)`（admin 面 `AdminGuard()`、openapi 面 `OpenapiAuth()`），gen-api 默认把域挂进 protected、`--public` 挂进 public；跨模块鉴权一律经 `account.Facade`（跨模块唯一正门，仍禁 import account internal）。

## 调用形态

mooth 是标准 CLI，经 go 安装命令装好后直接调用（本技能对安装渠道中立，不绑定 `go run` 等代码渠道）：

```bash
go install github.com/gomooth/mooth@latest   # mooth --version 应输出 TEMPLATE_LAYOUT_V6（与模板配套；漂移处置见排障）
mooth gen-api -c user -m order -d product -e all
```

**命令必须传全参数**：mooth 缺参数会进 huh 交互式询问，AI 会挂死。
含五追加命令：add-consumer（`--topic` 必填）、add-producer（`--topic` 必填）、
add-job（`--name` + `--spec` 必填）、add-cmd（`--name` 必填）、add-migration（`--name` 必填）。
例外：`remove-module` 缺名直接报用法错误不进交互；`regen-manifest` 无必填参数。

## 生成后收尾（零手工）

gen-api / gen-repo 的产物格式化（gofmt 落盘，语法破坏报错不落盘）、面壳路由
挂载（import + 调用，幂等）、迁移登记（model import 解开 + tables 追加）均已在
命令内闭环——失败时报错指路（锚缺失 / 模块缺面 / 包名冲突 / migrate.go 缺失 /
旧形态面壳门禁），不静默。gen-api 默认把域挂进面壳受保护组 `protected`
（fail-secure：面壳自带 `account.Facade.XXXGuard()` 链）；显式公开用
`--public`（挂公开组 `public`，同模块命名空间）。

new-module / add-face / 五追加命令：无必做手工步骤（登记/常量/锚点全自动；
add-job / add-cmd 模块已有同名登记的孤儿路径除外——按输出提示核验既有登记；
add-migration 缺省骨架返回跳过哨兵（不记账、每次启动重新参与）——补齐 Up 体
业务并删除哨兵行后才会真正执行）

细节与代码示例见对应 reference。

## 验证闭环

每条 mooth 命令收尾已**自动依次跑 `go build ./...` 与 `go vet ./...`**（失败指路
不回滚）——AI 生成后只需补测试：

```bash
make test-short
```

- archtest 含在测试套内，仍是两仓版本漂移红线——生成物过不了，先 `mooth doctor`
  对拍（漂移在命令第一秒已被硬报错，走到这里多为手工改动冲突）
- ecode 号段报错 → 补 `modules/<m>/README.md` 的 `ecode: Nxxx` 声明，或显式 `--ecode-start` 空段
- `--engine` 非 redis 的追加（连带启用引擎接线）后建议全量 `make test-full`（闸门态）：
  默认形态锚测试（queuer `TestNonRedisEnginesNotWiredByDefault`、
  example `TestRedisConsumerOnly`）会红——预期信号，见 `references/module-additions.md`

## 本地联调（例外路径）

兄弟仓 `../mooth` 存在（两仓同步开发）时，可构建本地二进制直跑，不经模块代理解析：

```bash
go build -C ../mooth -o mooth . && ../mooth/mooth gen-api -c user -m order -d product -e all
```

## 排障

- mooth 下载/运行报 sumdb 404（goproxy.cn 镜像对新伪版本传播延迟）→ `GONOSUMDB=github.com/gomooth` 前缀重试，属瞬态
- 子命令不存在 / 生成物 archtest 红 → mooth 与模板版本漂移：`mooth doctor` 对拍（权威源 `.mooth/layout`；第一秒硬报错给重装指令 `go install github.com/gomooth/mooth@latest`）
- 生成代码「不生效」→ gen-api/gen-repo 的挂载与登记已命令内闭环且失败即报错，
  先查命令输出报错（锚缺失/缺面/缺 migrate.go 均有指路）；再查引擎接线后配置切换

## references（按需读）

| 文件 | 场景 |
|------|------|
| `references/new-module.md` | 模块解剖、ecode 号段规则 |
| `references/add-face.md` | 补面行为与报错 |
| `references/module-additions.md` | 五追加命令（参数、生成物、--engine 连带启用、幂等语义；add-migration 的守卫与维护者旗标） |
| `references/gen-api.md` | 参数、生成物、gofmt+挂载两步、JWT 边界 |
| `references/gen-repo.md` | 参数、五件套行为、迁移登记、attr 精修 |
