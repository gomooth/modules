# 快速创建模块（从初始化到第一个业务闭环）

外部用户从拿到本模板到第一个业务闭环（建模块→建表→出 API→挂鉴权→验证）的完整旅程。
命令参数与行为细节见 [mooth 命令文档](https://github.com/gomooth/mooth/tree/main/docs)，
本页只讲**顺序与为什么**。

## 三道关卡（贯穿全程，无需操心）

mooth v0.2.0 起每条生成命令自带防线，出错时报错直接给出可粘贴的处置命令（未守护——mooth 仓域行为，守护面只对拍本仓测试树）：

| 关卡 | 时机 | 挡什么 |
|------|------|--------|
| 前置对拍 | 每条命令第一秒 | mooth 与模板结构版本漂移（仓根 `.mooth-layout` 声明结构版本，不匹配即硬报错并给重装指令） |
| 收尾编译 | 每条命令收尾 | 产物编译红（生成完自动依次 `go build ./...` 与 `go vet ./...`，失败不回滚、输出透传、指路 `mooth doctor`） |
| doctor 体检 | 随时（只读零写入） | 版本配套 / config 完整性 / 引擎接线 / 编译，一键全查（`--json` 供脚本与 AI 消费） |

## 旅程地图

```text
mooth init ─→ doctor ─→ new-module ─→ gen-repo ─→ gen-api ─→ add-ons ─→ build/test ─→ (退役)
```

1. **初始化**：`mooth init server-api`——克隆模板（缺省最新 tag）、重立 git（分支
   main）、拷贝 `storage/config/config.toml`（自 example）、立装自基线并编译自检，
   一条命令完成；改数据库连接等参数（config.toml 属部署环境文件，不入 git）。
   离线用 `--source` 指向本地模板仓克隆；无 mooth 的手工备选见仓库 README。
2. **体检**：`mooth doctor`——模板仓根执行，六项检查一次看清（mooth 的安装见
   [INSTALL](https://github.com/gomooth/mooth/blob/main/docs/INSTALL.md)）（config 缺失会以 ⚠️ 指路
   cp，不阻断）。装好 mooth 后的固定第一步。
3. **建模块**：`mooth new-module <name> --faces user,admin`——生成整棵领域模块子树
   （面壳/模型/DAO/service/ecode 号段/单测范本）并重生成装配清单。HTTP 面壳自带受保护
   路由组（挂 `account.Facade` 鉴权中间件），业务域 API 默认挂进去（fail-secure）（未守护——生成物落使用者仓）。
4. **建数据层**：`mooth gen-repo -m <name> -d <db> -s schema.sql -t <table>`——从 SQL
   生成 model/dao/filter/attr/cache 五件套（cache 按旗标），migrate.go 自动登记表（decimal 等外部依赖自动
   补进 go.mod）。
5. **出 API**：`mooth gen-api -c user -m <name> -d <domain> -e all`——生成 controller/
   service/request 响应三件，自动挂载到面壳受保护组、联动登记域错误码（ecode）与
   多语言词条。
6. **追加能力**：`mooth add-consumer/add-producer/add-job/add-cmd`——按 topic/任务/命令
   粒度追加，`--engine kafka` 等非 redis 引擎自动连带接线（go get + 注册块 + tidy +
   配置段四落点），接线归属登记在仓根 `.mooth-engines.toml`（随项目入库；模块退役时
   该引擎已无其他使用方，接线一并拆除）。
7. **验证**：`go build ./... && go test ./... -short`——生成命令收尾已自动跑过 build 与
   vet，这里补 test（范本测试随模块生成）。
8. **退役**：`mooth remove-module <name>`——先 `--dry-run` 预演（AST 依赖扫描列出调用
   方），确认后删除整树并重生成清单，ecode 号段自动释放。

## 决策流

**数据先行：`gen-repo` 先于 `gen-api`。** gen-api 的 service 产物是可跑骨架
（校验与调用层留 TODO 待填），先把表结构落成数据层再生成 API——写 service 实现时
model/dao 已在位，一次写完业务代码，不必生成 API 后再折返补数据层。旅程地图即此序。

- **选面**（`--faces`）：`user` 用户端 / `admin` 管理端 / `openapi` 三方开放面（HTTP，
  各自端口）；`job` 定时任务与命令宿主；`consumer` 消息消费者。最少一面，后续可
  `add-face` 追加。
- **选引擎**（consumer/producer）：`redis` 缺省（模板已接线零动作）；`kafka`/`httpsqs`/
  `rabbitmq` 需 `--engine` 显式指定——mooth 连带启用接线（go get + engines.go 注册块 +
  tidy + 配置段；归属登记在仓根 `.mooth-engines.toml`，随项目入库），但
  `[consumer].engine` / `[producer].engine` 的切换是部署决策，自行修改。
- **公开路由**：gen-api 默认挂受保护组（鉴权中间件生效）；确需公开的域（如健康探针类）
  加 `--public` 显式声明——绝不静默裸奔（未守护——生成物落使用者仓）。
- **改既有业务逻辑**：不用 mooth——直接编辑模块代码（脚手架只管生成与退役）。

## 极简 checklist

```bash
mooth doctor                                          # 体检（⚠️ 指路 cp 就先做 cp）
mooth new-module order --faces user,admin             # 建模块
mooth gen-repo -m order -d platform -s schema.sql -t products     # 数据先行
mooth gen-api -c user -m order -d product -e all      # 出 API（默认受保护组）
mooth add-job order --name order.cleanup --spec "*/10 * * * *"
mooth add-consumer order --topic order.created --engine kafka
go build ./... && go test ./... -short
mooth remove-module order --dry-run                   # 退役预演（确认后去 --dry-run）
```

非交互环境（CI/脚本/AI）调用一律加 `--no-interactive`——缺参直接报错并给出完整命令示例，
不进交互表单（未守护——mooth 仓域行为）。排障（安装 404 / 版本漂移 / 依赖缺失）见
[INSTALL 故障排除](https://github.com/gomooth/mooth/blob/main/docs/INSTALL.md)。
