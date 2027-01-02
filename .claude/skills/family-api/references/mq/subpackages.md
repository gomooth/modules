# mq 公开子包速览

根仓其余平铺包是四驱动仓共享的内核（自 pkg/mq/internal 公开化而来——五仓结构下 internal 对独立驱动仓不可见），属 gomooth 组织内的公开契约面：接口变更需根仓发版、驱动仓升级引用。**消费方（模板与服务）不直接 import 它们**——统一接口经根包 `github.com/gomooth/mq` re-export 使用，引擎行为经所选驱动仓生效。

## 何时用 / 何时不用

写业务消费/生产不用这些包；读懂引擎行为（重试节奏、指标、链路）或给家族新增驱动时才进来看。

- `consume` — 主动拉取引擎（redis/httpsqs）的通用消费循环 `ConsumeLoop`（fetch → 提取链路 → handler → 重试策略；kafka 不走此循环，走 sarama ConsumerGroup 回调）。模板零直接引用。
- `types` — 统一类型权威定义（Message/IProducer/IConsumeServer/IHandler/RetryMode/RegisterOption），根包 re-export 面。模板零直接引用。
- `retry` — 同步/再入队两种重试策略（`NewSyncStrategy`/`NewRequeueStrategy`）与耗尽安置 `HandleExhausted`（死信优先于失败回调；安置失败错误上浮，调用方不得清理确认标记）。模板零直接引用。
- `metrics` — 消费/生产指标收集器（`messages{topic,group,outcome}`/`retries`/`dead_letters`/`errors`，prefix 区分 MQ 实现）。模板零直接引用。
- `attempt_tracker` — 再入队模式重试次数跟踪（消息键 = sha256 队列+内容前 16 字符；内置后台自动清理，消费者 Shutdown 须 `Close()`）。模板零直接引用。
- `engine` — 引擎共享生命周期基座 `Base`（Idle→Running→ShuttingDown→Closed 状态机 CAS、`SafeGo`/`GoRestart` panic 自愈 goroutine）。模板零直接引用。
- `logutil` — MQ 内部日志接口 `Logger`（`ErrorContext` 行尾自动注入 trace_id）与 `ShouldEmit` 限频。模板仅 1 处直引（queuer 失败落库限频告警）。
- `traceutil` — JSON 消息体的 OTel 链路注入/提取（`InjectTraceContext`/`ExtractTraceContext`，非 JSON 原样返回）。模板零直接引用（redis/httpsqs 生产消费路径内部使用）。

## 陷阱

- 内核包是四仓共享契约面：改签名要根仓发版 + 四驱动仓升级引用——加能力前先确认根包 re-export 面是否已覆盖。
- `attempt_tracker.MessageKey` 同队列同内容共享重试计数（引擎备份按值定位、无消息身份）——内容相同的两条消息会被当成同一条计重试（刻意保留的已知限界）。
- `logutil.ShouldEmit` 是抽样近似（首条即报、此后每 step 条一条）；测试断言日志输出时跨轮抑制需 `ResetEmitForTest` 复位（count=2 复跑幂等）。

## 最小示例

```go
// 内核包不进业务代码——业务用法见 mq 篇；驱动仓侧以 redis 消费循环为例：
mqconsume.ConsumeLoop(ctx, mqconsume.LoopConfig{
    MQSystem: "redis", QueueName: q, EmptySleep: time.Second,
}, fetcher, strategy) // fetcher/strategy 由引擎实现提供
```

## 签名
`go doc -all github.com/gomooth/mq/consume`
`go doc -all github.com/gomooth/mq/types`
`go doc -all github.com/gomooth/mq/retry`
`go doc -all github.com/gomooth/mq/metrics`
`go doc -all github.com/gomooth/mq/attempt_tracker`
`go doc -all github.com/gomooth/mq/engine`
`go doc -all github.com/gomooth/mq/logutil`
`go doc -all github.com/gomooth/mq/traceutil`
