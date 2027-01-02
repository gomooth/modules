# framework/telemetry

可观测性统一入口：全局 `Provider` 聚合 tracing/metrics/logs 三信号，`SetProvider` 同时同步 OTel 全局 TracerProvider/MeterProvider；`Tracer`/`Meter` 快捷方式直接返回 OTel 原生接口，不做委托包装。

## 何时用 / 何时不用

代码里取 `Tracer`/`Meter` 打点时用；SDK 初始化与 OTel 导出器的接线在平台 `internal/telemetry`，业务侧不建 Provider。与 `logger` 的边界：logger 是文本日志，遥测 Provider 是三信号统一面。第三方库经全局同步自动受益。

## 陷阱

- `SetProvider(nil)` 重置为 noop；`OnProviderSet` 的回调在注册时立即执行一次，晚注册的组件也能拿到当前 Provider。
- `ResetProviderSetCallbacks` 仅供测试，生产代码禁用。

## 最小示例

```go
tr := telemetry.Tracer("mycomponent")
ctx, span := tr.Start(ctx, "enqueue") // OTel 原生 trace.Tracer
defer span.End()

m := telemetry.Meter("mycomponent")
cnt, _ := m.Int64Counter("jobs_total")
cnt.Add(ctx, 1)
```

## 签名
`go doc -all github.com/gomooth/framework/telemetry`
