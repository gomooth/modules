---
paths:
  - "/modules/**"
  - "/modules/*/internal/**"
  - "/shared/**"
---

# 通用编码约定

跨切面的核心约定，适用于应用层、repository、domain。各路径作用域的具体规则见同目录其他文件。

## 工厂函数模式

`NewXxx()` 工厂函数**不接受** `ctx` 参数，上下文通过各方法参数传递。接口公开、实现私有，工厂返回接口类型（`func NewUser() IUser`）。

## 全局组件

配置、日志、数据库、Redis、分布式锁、缓存等全局组件的访问方式和禁用行为见 `docs/architecture.md`「全局组件访问」。所有组件（Redis/Locker/Cache）未启用时访问返回错误，使用前务必检查。

## 错误码编号规则

错误码按位数分层（**位数即命名空间**，只约定 4-6 位）：4 位 = shared 语义码、5 位 = 自建模块码、6 位 = 市场模块码。位数分区使自建与市场模块**结构性不撞码**（自建永远 5 位、市场永远 6 位）。模序=码/1000 恒成立（5 位模序 10-99；6 位前 3 位模序 100-999，市场模块序号从 101 起分配）。新增错误码在对应文件 `// NOTE:` 之后按分类递增：

| 范围 | 定义位置 | 用途 |
|------|---------|------|
| `3xxx` | `shared/ecode/error_code.go` | 请求/数据错误（通用语义） |
| `4xxx` | `shared/ecode/error_code.go` | 认证/授权错误（通用语义） |
| `10001–99999` | `modules/<模块>/internal/ecode` | 自建模块码（5 位，模序号 10-99×1000，mooth 自动分配；段声明见模块 README `ecode: Nxxxx`） |
| `101000–999999` | 市场仓模块 `internal/ecode` | 市场模块码（6 位，前 3 位模序 100-999，序号 101 起分配；每模块 999 码） |

## 语言包与国际化

翻译文件按语言标识（如 `zh-CN`、`en-US`）分放两处：通用码词条在 `shared/lang/langs/`，模块码词条在 `modules/<模块>/langs/`；错误 KEY 保持 **code 数值升序**（如 3001 → 3010 → 4000 → 100000，archtest 守护断言）；支持的语言标识以这两处实际文件为准。

消息码用于国际化，编号从 `100000` 开始，定义在 `shared/lang/msg.go` 的 `// NOTE:` 之后递增。启用方式：

- 面内响应统一：`lang.NewResponse(ctx, true)`（`shared/lang` 共享权威，i18n 错误翻译）；account 模块内等价薄壳 `helper.NewResponse(ctx, true)`（模块私有，跨模块勿 import）

## 格式与 import 纪律

- 提交前 `make fmt`（`goimports -local server-api`，gofmt 超集：格式 +
  import 三段归位）。CI gate job 与 pre-commit 本地闸同口径
  `goimports -l -local server-api`，段内混排（std/三方/本项目同段）
  即不过闸。
- import 分段恒为三段制：std / 三方 / 本项目（`server-api` 前缀，末段），
  段内按路径字母序，三方合并一段。样例：

```go
import (
	"context"
	"time"

	"gorm.io/gorm"

	"server-api/internal/global"
)
```

## 日志与链路追踪

- **业务日志一律用 `slog.InfoContext(ctx, ...)` 等 `*Context` 形式**。判据：函数作用域内能拿到真实 ctx（形参 ctx / `c.Request.Context()`）才传——链路上的日志才会自动携带 `trace_id`/`span_id`（`[app.trace]` 开启时，行尾追加）。纯启动期/挂载期日志保持 `slog.Info`，不强包 Background。
- 工厂函数模式不变（见上）——ctx 仍经方法参数传递，链路 ctx 从入口（HTTP 请求 / cron 轮次 / MQ 消费 / cmd）自然流入。
- 出站 HTTP 调用注入链路：`telemetry.InjectTraceHeader(ctx, header)`（`internal/telemetry`，无有效 span 时不注入）。
- MQ 生产传 ctx 即传播（kafka 经消息 header、redis/httpsqs 仅 JSON payload 且会向 payload 追加字段——异构消费方须知）。
- `sample_ratio` 缺省 0.0=全丢弃：`[app.trace]` 段手写时必须显式 `sample_ratio = 1.0`；trace 段不支持热重载，改动需重启。

## 设计模式

- **分层架构**：`Controller → Service → Repository(DAO + Cache) → Database`，依赖单向 — 详见 `docs/architecture.md`
- **私有结构体 + 公开工厂函数**：`type user struct{}` + `func NewUser() IUser`

## 嵌入字段字面量初始化

结构体字面量初始化含嵌入字段（如 `httpmodel.ResponseModel`）时，直接使用提升字段键（promoted field），不写嵌入类型包装——静态检查（embedded field type can be removed from struct literal）同口径：

```go
// 好：提升字段直写
return &entity{ID: m.ID, Title: m.Title}

// 避免：嵌入类型包装
return &entity{ResponseModel: httpmodel.ResponseModel{ID: m.ID}, Title: m.Title}
```

外层与嵌入字段同名冲突时才显式包装消歧。
