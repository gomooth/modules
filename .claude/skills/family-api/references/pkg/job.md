# pkg/job

任务包装器：`ICommandJob`（`Run(ctx, args...)`）是任务统一形态，`NewCronJobWrapper` 产 `IWrapper` 把任务包成 `cron.Job`——内置重试（`WrapWithMaxRetry`）、整体超时（`WrapWithTimeout`）、日志（`WrapWithLogger`）、panic 恢复（`WrapWithPanicHandler`）、失败保存回调（`WrapWithFailedSaver`）。任务登记与 core 组织约定见 `.claude/rules/job-cron.md`。

## 何时用 / 何时不用

cron 定时任务与一次性命令的执行外壳用本包；注册接口（`ICronjobRegister`/`ICommandRegister`）由平台运行器（`server/crontab` 等）实现，模块侧只写 `ICommandJob` 实现 + 在模块登记。MQ 消费不是任务——不经本包。

## 陷阱

- `WrapWithTimeout` 传 0（默认）表示整体重试循环无超时：长任务建议显式设置，防单轮挂死占住执行槽。
- `WrapWithFailedSaver` 自 v0.4.0 起 ctx 为首参（即该轮次链路，含轮次 span）；失败落库/日志经它挂进链路。
- `WrapWithMaxRetry` 的重试与超时叠加时，超时约束的是整体循环而非单轮。

## 最小示例

```go
wrapper := job.NewCronJobWrapper(
    job.WrapWithMaxRetry(3),
    job.WrapWithTimeout(10*time.Minute),
    job.WrapWithFailedSaver(func(ctx context.Context, name string, in []string, err error) {
        // 失败落库/告警，ctx 即该轮次链路
    }),
)
cj := wrapper.FromCommandJob(ctx, "audit.purge", purgeJob) // cron.Job
```

## 签名
`go doc -all github.com/gomooth/pkg/job`
