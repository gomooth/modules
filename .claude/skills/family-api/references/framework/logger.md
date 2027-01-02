# framework/logger

slog 日志器工厂：控制台/文件（自动分割）两种输出，格式、等级、采样、堆栈存储可配；`SetDefault` 接管 slog 全局方法；`RestyWrapper` 把 slog 适配为 resty 日志器。日志约定见 `.claude/rules/log-standard.md`。

## 何时用 / 何时不用

进程内所有 slog 日志器的创建入口。模块内不自建——经平台注入的 logger 使用；本包服务于装配层与独立工具。与 `telemetry` 的边界：logger 承载文本日志，遥测三信号（trace/metric/log provider）在 telemetry。

## 陷阱

- `WithFormatString` 只有 "json" 按 JSON 处理，其余值（含空串）一律按 text。
- `WithSampling` 未配置的级别不限流；Error 级别默认不限，除非在 `LevelRates` 显式配置。
- `NewFileLogger` 的文件分割由实现内处理，调用方只给路径。

## 最小示例

```go
log := logger.NewConsoleLogger(
    logger.WithLevelString("debug"),
    logger.WithFormatString("json"),
)
logger.SetDefault(log) // 之后可直接 slog.Info(...)
// resty 客户端：client.SetLogger(logger.RestyWrapper(log))
```

## 签名
`go doc -all github.com/gomooth/framework/logger`
