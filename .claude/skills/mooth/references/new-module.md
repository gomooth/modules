# new-module — 生成新领域模块

在 `modules/` 下生成整棵模块子树，并独占重生成模块清单 `modules/modules.go`（`fwmod.IModule` 切片循环装配，Register + Release 双向闭环；由 mooth 独占维护，无人手工编辑）。

## 命令形态

```bash
mooth new-module <name> --faces user,admin
```

## 参数表

| 参数 | 说明 |
|------|------|
| `<name>` | 模块名：小写字母数字、字母开头（成为包名与 `modules/<name>/` 目录名） |
| `--faces, -f` | 面集合（逗号分隔）：`user / admin / openapi / job / consumer`，至少一面 |
| `--ecode-start` | ecode 模块序号（两位）：缺省自动扫描分配；显式传 11-99（模块码五位制 11001-99999；10 段 10000-10999 为族平台码、6 位段为市场模块保留） |

## 行为要点

- 生成物解剖：模块根（`<name>.go` 的私有 `module` 类型——`Register()` 装配路由+迁移+启动钩子、`Release()` 配对释放、`var Module` 出口（`fwmod.IModule`）；`facade.go` 的 `IFacade` 接口 + `var Facade` 单例 + 私有实现（跨模块只读契约）、`migrate.go` 迁移登记）；HTTP 面（`userapi/` 等面壳 `main.go` + `internal/service/<face>/` 能力包；域子包 router+controller 经 gen-api 生成）；job 面与 consumer 面的登记；`internal/{core,model,dao,cache,attr,filter,ecode}`；`langs/{zh-CN,en-US}.json`；`README.md`
- ecode 号段自动分配：扫描 `modules/*/README.md` 的 `ecode: NNxxx` 声明取下一空段（两位模块序号 11-99；10 段属族平台码不开放模块）。不猜：存在无声明模块、同段重复或号段占满时报错。段号以扫描结果为准（当前占用如 account=11xxx、audit=12xxx、system=13xxx、example=14xxx，勿硬记）
- `README.md` 首部写入 `ecode: Nxxx` 号段声明——后续号段扫描依赖它，勿删
- 产物已自动 gofmt，无需手工补
- 模块错误码递增登记在 `modules/<m>/internal/ecode/ecode.go` 的 NOTE 后，文案登记 `modules/<m>/langs/*.json`（lang 管线自动发现）

## 生成后收尾

无必做手工步骤。验证：

```bash
go test ./... -short   # 收尾 build 已内建，AI 只补 test
```

## 错误与注意

- 号段报错（缺声明/重复/占满）→ 补对应模块 README 的 ecode 声明，或显式 `--ecode-start` 空段
- 模块名非法（大写、连字符、数字开头）→ 拒绝
- 生成物过不了守护测试（archtest）→ mooth 与模板仓版本漂移：`mooth doctor` 定位（漂移本会在命令第一秒被前置对拍硬报错，走到这里多为手工改动冲突）
