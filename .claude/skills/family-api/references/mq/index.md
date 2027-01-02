# mq

gomooth MQ 家族根包：统一消息接口（`IProducer`/`IConsumeServer`/`Message`/`RegisterOption`）与 re-export 面——消费方只应 import 本包与各驱动仓（mq-redis/mq-kafka/mq-rabbit/mq-httpsqs）。四引擎的 Consumer/Producer 均实现 `app.IApp`（生命周期经 app.Manager 统一管理）；模板侧装配与业务入口在 `internal/mqhelper`（`GetProducer`/`RegisterEngine`/`registry.Consumer`）。

## 何时用 / 何时不用

业务侧只碰三样：`mq.FuncHandler` 写引擎无关 handler、`mqhelper.GetProducer()` 拿生产者、需自有补偿时实现 `mq.DeadLetterHandler`。引擎仓的 `NewEngine/NewProducer` 只由模板 wiring（`internal/server/queuer/engines.go`）与测试调用；引擎选择是部署决策（`[consumer].engine`/`[producer].engine`），不写进代码。消费/生产约定见 `.claude/rules/consumer.md` 与 `docs/mq.md`（引擎矩阵、失败闭环、毒消息时间线都在那边，本篇不重复）。

### 四引擎接线入口（模板 wiring 用）

| 引擎仓 | 消费构造 | 生产构造 | EngineConfig 字段 |
|---|---|---|---|
| mq-redis | `NewEngine(cfg)` / `NewConsumer(opts...)` | `NewProducer(cfg, opts...)` | Addr/Password/DB/FailedHandler |
| mq-kafka | `NewEngine(cfg)` / `NewConsumer(opts...)` | `NewProducer(cfg, opts...)` | Addrs/FailedHandler |
| mq-rabbit | `NewEngine(cfg)` / `NewConsumer(opts...)` | `NewProducer(cfg, opts...)` | URL/Exchange/FailedHandler |
| mq-httpsqs | `NewEngine(cfg)` / `NewConsumer(opts...)` | `NewProducer(cfg, opts...)` | Addr/Password/TimeoutSec/FailedHandler |

四仓同构三件：`NewEngine(cfg EngineConfig) (mq.IConsumeServer, error)`（空地址构造即报错，不静默）、`DefaultFailedHandlerFunc(logger logutil.Logger) types.FailedHandlerFunc`（默认失败回调：记失败日志）、`NewConsumer(opts ...ConsumerOption)`（opts-only，地址经 `WithAddr`/`WithBrokers` 注入）。

## 陷阱

- 引擎缺省不对称：`[consumer].engine` 缺省 redis，`[producer].engine` **显式必填**——未配置/留空即报错，防存量部署静默切引擎（守护测试 `TestGetProducerNoEngine`）。
- 消费 handler 直接用引擎传入的 ctx：四引擎均做链路传播（redis/httpsqs 注入 JSON 消息体、kafka/rabbit 注入消息头 W3C traceparent），消费端已提取并建 span——勿自行从消息解析。
- `WithMaxRetry` 缺省按引擎不同：redis/httpsqs/rabbit 默认 3，**kafka 默认 0（不重试）**；0 = 不重试。
- rabbit v1 仅支持 `RetryModeSync`（Nack 立即重投，无延迟）；`RetryModeRequeue` 显式报错。
- `Message` 有私有 system 字段，外部只能经 `NewRedisMessage`/`NewKafkaMessage`/`NewRabbitMessage`/`NewHttpsqSMessage` 构造；`SetStrictMode(true)` 后 `Validate` 校验 MQ 专属字段只在对应类型上使用。
- kafka 异步重试（`RetryModeAsync`）存储后端二选一：`MemoryRetryStore`（内存水位线，重启即丢）或 `RedisRetryStore`（持久化，offset 立即提交）。
- httpsqs 消费 `WithHTTPSQSClient` 必填（Start 时校验）；生产者生命周期由平台统一收口（`GetProducer` 懒构造单例），业务勿自管。

## 最小示例

```go
// 消费：引擎无关 handler（登记与 core 组织见 rules/consumer.md）
var TestHandler mq.IHandler = mq.FuncHandler(func(ctx context.Context, msg mq.Message) error {
    slog.InfoContext(ctx, "receive", "queue", msg.Queue, "data", string(msg.Data))
    return nil
})

// 生产：模板统一走平台生产者单例（[producer].engine 显式必填）
pusher, err := mqhelper.GetProducer()
err = pusher.Produce(ctx, core.TopicTest, data) // kafka 有序场景加 mq.WithOrderKey("分区键")
```

## 高频签名

```go
// 统一接口（re-export 自 mq/types）
type IHandler interface{ Handle(ctx context.Context, msg Message) error }
// IProducer：Start / Shutdown / Produce(ctx, dest, message []byte, opts ...ProduceOption)
//            / ProduceBatch(ctx, dest, messages [][]byte, opts ...ProduceOption)
// IConsumeServer：Register(dest string, handler IHandler, opts ...RegisterOption) error
//            / Start / Shutdown / HealthCheck / Count
type Message struct{ Queue string; Data []byte; Group string; Pos int64 } // kafka=Group/topic、httpsqs=Pos
type FailedHandlerFunc func(ctx context.Context, msg Message, err error)
type DeadLetterHandler interface{ OnDeadLetter(ctx context.Context, msg Message, lastErr error) error }

// 消息构造（唯一合法入口）
func NewRedisMessage(queue string, data []byte) Message
func NewKafkaMessage(group, topic string, data []byte) Message
func NewRabbitMessage(queue string, data []byte) Message
func NewHttpsqSMessage(queue string, data []byte, pos int64) Message

// 选项与重试模式
func WithOrderKey(key string) ProduceOption               // kafka 有序分区键；非 kafka 实现忽略
func WithGroup(group string) RegisterOption               // kafka consumer group
func WithExtraTopics(topics ...string) RegisterOption     // kafka 额外 topic
func WithQueueOptions(opts ...QueueOption) RegisterOption // httpsqs 单队列配置
const RetryModeSync = types.RetryModeSync                 // 同步阻塞重试
const RetryModeRequeue = types.RetryModeRequeue           // 再入队重试（rabbit 显式不支持）
```

## 签名
`go doc -all github.com/gomooth/mq`
`go doc -all github.com/gomooth/mq-redis`
`go doc -all github.com/gomooth/mq-kafka`
`go doc -all github.com/gomooth/mq-rabbit`
`go doc -all github.com/gomooth/mq-httpsqs`
