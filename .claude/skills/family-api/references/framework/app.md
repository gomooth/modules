# framework/app

应用生命周期管理：`IManager` 注册多个 `IApp`（`Start`/`Shutdown`），统一启动与逆序优雅关闭，支持启动/关闭超时与 `HealthChecker` 健康检查。

## 何时用 / 何时不用

进程内编排多个可启停组件（HTTP 端口、cron、consumer、worker）的启动顺序、优雅关闭与超时收口时用；组件实现 `IApp`，可选实现 `HealthChecker` 纳入健康检查。不要与 `framework/module` 混用：module 是装配期协议（`Register` 纯登记 / `Release` 释放），app 是运行期编排（真启停）——模块接线走 module，进程装配走 app；端口运行器已消费本包，业务代码一般只实现 `IApp`，不自建 manager。

## 陷阱

- `ReportFailure` 非阻塞：故障通道已满（已有故障在处理中）时直接丢弃；错误经优雅关闭链由 `Run` 返回（调用方据此非零退出）。
- 优雅关闭超时默认 30 秒（`WithShutdownTimeout`）；单应用启动超时默认不限制（`WithStartupTimeout` 传 0 表示不限制）。
- 未实现 `HealthChecker` 的 `IApp` 一律视为健康。

## 最小示例

```go
mgr := app.NewManager(
    app.WithApp(httpServer), // 组件实现 app.IApp（Start/Shutdown）
    app.WithApp(consumerRunner),
    app.WithShutdownTimeout(30 * time.Second),
)
if err := mgr.Run(ctx); err != nil {
    os.Exit(1) // 启动失败或 ReportFailure 上报的运行期致命错误经此返回
}
_ = mgr.IsHealthy(ctx) // 健康检查：返回第一个非 nil 错误
```

## 签名
`go doc -all github.com/gomooth/framework/app`
