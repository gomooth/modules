---
paths:
  - "/modules/**"
  - "/shared/**"
---

# 通用编码约定

跨切面的核心约定，适用于应用层、repository、domain。各路径作用域的具体规则见同目录其他文件。

## 工厂函数模式

`NewXxx()` 工厂函数**不接受** `ctx` 参数，上下文通过各方法参数传递。接口公开、实现私有，工厂返回接口类型（`func NewUser() IUser`）。

## 全局组件

配置、日志、数据库、Redis、分布式锁、缓存等全局组件的访问方式和禁用行为见 `docs/architecture.md`「全局组件访问」。所有组件（Redis/Locker/Cache）未启用时访问返回错误，使用前务必检查。

## 错误码与词条

位数分区（4 位 shared / 5 位自建 / 6 位市场）、NOTE 锚递增与词条规范（键序、`lang.NewResponse`）见 [ecode-lang-standard.md](ecode-lang-standard.md)——编辑 ecode/langs 路径自动注入；service 侧构造器选择见 service-standard「Service 错误处理」。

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
