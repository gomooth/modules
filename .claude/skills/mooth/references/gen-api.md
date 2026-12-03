# gen-api — 面内生成业务域

在既有模块的面内生成业务域代码（controller / service / request / response / 路由分组）。

## 命令形态

```bash
mooth gen-api -c user -m order -d product -e all
```

## 参数表

| 参数 | 缩写 | 必填 | 说明 |
|------|------|------|------|
| `--client` | `-c` | 是 | 面端口：`user`（userapi，:8000）/ `admin`（adminapi，:8001）/ `openapi`（openapi，:8002） |
| `--module` | `-m` | 是 | 目标模块树名（`modules/<m>`，须已由 new-module 创建） |
| `--domain` | `-d` | 否 | 业务域（缺省与模块同名；单模块单域起步） |
| `--endpoint` | `-e` | 否 | `all`（分页/创建/详情/修改/删除，默认）/ `read`（分页/详情）/ `write`（创建/修改/删除） |

## 行为要点

生成物（以 `client=user -m order -d product` 为例。命名规则：**面壳目录 = client 名加 `api` 后缀**（userapi/adminapi；openapi 例外，面壳目录就叫 `openapi`）；**能力包目录 = client 名**（`internal/service/user/`））：

```
modules/order/userapi/product/router.go        # 域路由分组（package product，导出 Register）
modules/order/userapi/product/controller.go    # 薄 controller：参数解析与响应封装
modules/order/internal/service/user/product/{service,request,response}.go
```

- 生成端点是**可跑骨架**，全链路（bind → Validate → service → 响应）直接通——controller 的 create/modify 已接线 `in.Validate()`，`Validate()` 空实现 `return nil`（加字段后在函数体首行 TODO 填校验）；service 方法返回零值，`First` 注释含 `WithXCode` + 模块 ecode 的业务错误示范。域生成自动联动 ecode/langs：`internal/ecode/ecode.go` NOTE 锚后追加 `<Title>NotFound` 码（max+1、幂等）、`langs/*.json` 插词条（字典序、glob 驱动有几个语言文件写几个）。真正的业务量在：request 字段与 `Validate()`、response entity、service 接 dao（参照 `modules/account/internal/service/admin/user/` 的 `dbquery.NewQuery` + `toEntity` 显式转换模式）
- **鉴权开箱即用**：新模块面壳前缀经 `facepath.Prefix("<端口>", "<模块>")`（端口隔离模式运行时决定），自带公开组 `public`（无 guard）与受保护组 `protected := router.Group(facepath.Prefix(...), account.Facade.UserGuard()...)`（admin 面 `AdminGuard()`、openapi 面 `OpenapiAuth()`），gen-api 默认把域挂进 protected（fail-secure）、`--public` 挂进 public；跨模块鉴权一律经 `account.Facade`（跨模块唯一正门），openapi 域取三方应用用 `account.Facade.ParseOpenAPP(ctx)`

## 生成后行为（命令内闭环）

- **产物格式化**：落盘前自动 gofmt（语法破坏报错带文件名、不落盘）——无需手工 goimports
- **面壳自动挂载**：域产物落盘后，mooth 自动改写面壳 `main.go`——追加 import 与
  `<domain>.Register(protected)` 调用（插入在 NOTE 锚注释块之后），改写后经 goimports
  规范化。幂等：重跑检测到已挂载即跳过，手改内容零丢失。
  默认挂受保护组（fail-secure——域路由整体过 JWT/角色链）；显式公开端点用
  `--public` 旗标挂**公开组 `public`**（同模块命名空间、无 guard——路径如 `/user/order/products`，不落端口根）；挂载后手工调整分组（已挂载
  检测使后续重跑不触碰手改形态）
- **报错不猜**：模块无该面（面壳 main.go 缺失）→ 报错指 `mooth add-face` 且零目录
  残留；面壳 NOTE 锚缺失 → 报错给两行手工挂载示例；同包名冲突 → 报错指路手工别名；
  **旧形态面壳（public/protected 双组声明不完整）→ 硬报错给三行升级示例**（`--public` 同样触发——
  门禁是面壳形态检测；绝不静默降级挂裸 router）

openapi 面新域：完整签名鉴权已随 protected 组默认生效；凭证类端点（仅 AppID）域内经 `account.Facade.OpenapiAuthWithoutSign()` 显式组合（「认证域例外」的 openapi 对应物）。

验证：`go test ./... -short`（收尾 build 与 vet 已由 mooth 命令内建；archtest 含在测试套内）

## 重跑与覆盖保护

生成前逐个目标文件与磁盘现状比对：不存在 → 写入；已存在且内容与生成结果相同 →
跳过（不重写）；已存在但内容不同 → 默认**不覆盖**——拒绝先于任何写盘（零写盘），
命令以非零退出码结束并列出这些文件与两条出路：加 `--force` 覆盖（原文件先备份到
仓根 `.mooth-gen-backup/<时间戳>/`），或手工合并后重跑。交互式终端下逐个询问是否
覆盖；已同意写入的文件先落盘，此后出错仍照跑收尾编译自检（已写入文件可能与保留的
手写文件不配套，自检结果如实打印）。`--dry-run` 只打印「将要写入」与「将会冲突」
两类清单，不创建任何文件或目录。

## 错误与注意

- 面端口不在白名单 → 报错并列合法值；非法标识符（大写/连字符/数字开头）→ 拒绝
- `modules/<m>` 不存在 → 拒绝，提示先 `mooth new-module`
- 缺参数会进 huh 交互式询问——非交互环境直接报错并给完整命令示例；脚本与 AI 调用一律加 --no-interactive
