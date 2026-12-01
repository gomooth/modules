# add-face — 给既有模块补面

给 `modules/<m>` 补一个面：渲染该面文件（面壳 `main.go` + 能力包）、在模块根 `Register()` 方法的 NOTE 锚前追加登记（既有手改内容不重排）、同步重生成模块清单。

## 命令形态

```bash
mooth add-face demo --face consumer
```

## 参数表

| 参数 | 说明 |
|------|------|
| `<name>` | 既有模块名（`modules/<name>` 须已由 new-module 创建） |
| `--face, -f` | 单个面名：`user / admin / openapi / job / consumer` |

## 行为要点

- 渲染该面：HTTP 面（面壳目录 `userapi/adminapi/openapi`：`main.go` 组合域 Register + `internal/service/<face>/` 能力包；域子包经 gen-api 生成）；job/consumer 按对应形态登记
- 登记点：模块根 `Register()` 方法内 NOTE 锚前追加——不重排既有手改内容
- 清单 `modules/modules.go`（`fwmod.IModule` 切片）同步重生成（mooth 独占维护）
- 产物已自动 gofmt

## 生成后收尾

无必做手工步骤。验证同 new-module：`go test ./... -short`（收尾 build 已内建）

## 错误与注意

- 模块不存在 → 报错退出（先 `mooth new-module <name>` 创建）
- 面已存在 / 非法面名 → 报错退出
