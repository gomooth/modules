# framework/retry
> 使用方零引用，用前评估收益。

通用重试：`Do(ctx, cfg, fn)` 按 `Config`（最大次数 + 退避策略 + 重试谓词）重试；退避策略三件 `FixedDelay`/`LinearDelay`/`ExponentialDelay`（可加 Jitter 防惊群），自定义实现 `BackoffStrategy` 接口。

## 何时用 / 何时不用

对「可失败、可重入」的外部调用（出站 HTTP、锁竞争、任务内小步重试）做结构化重试时用；出站 HTTP 优先用 `pkg/http/xclient.WithRetry`（客户端级），MQ 的重试队列语义在 mq 家族。ctx 取消即停，`attempt` 从 0 起。

## 陷阱

- `MaxAttempts` 为 0 时使用默认值 10；`InfiniteRetry`（math.MaxUint）表示无限重试，须确保 ctx 会取消，否则挂死。
- `Strategy` 为 nil 时默认 `FixedDelay{Wait: time.Second}`（每秒一次，可能偏密）。
- `RetryIf` 为 nil 时所有错误都重试——不可重入的错误（参数错、约束冲突）须显式排除。

## 最小示例

```go
err := retry.Do(ctx, retry.Config{
    MaxAttempts: 3,
    Strategy:    &retry.ExponentialDelay{Base: time.Second, Max: 30 * time.Second, Jitter: true},
    RetryIf:     func(err error) bool { return !errors.Is(err, context.Canceled) },
}, func(attempt uint) error {
    return callRemote(ctx) // attempt 从 0 开始
})
```

## 签名
`go doc -all github.com/gomooth/framework/retry`
