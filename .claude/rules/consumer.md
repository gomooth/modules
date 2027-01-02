---
paths:
  - "/modules/*/consumer/**"
  - "/modules/*/internal/core/**"
  - "/modules/*/module.go"
---

# 消费者约定

## 登记区前插锚

mooth 生成的 `module.go` 登记区恒带前插锚 `// NOTE: 新消费者登记加在此处之前`（恒在登记区末尾，新代码插其上方）。手写模块保持同形态；标记形态与空行约定见 coding-standard「注释约定」。

## Consumer 组织（按 topic 分文件）

消费者按 **topic** 分文件（handler 引擎无关，不按引擎分文件），落面
`modules/<模块>/consumer/<topic_snake>.go`：

```
modules/example/consumer/
└── test.go              # TopicTest 的引擎无关 handler（TestHandler）
```

快速路径：`mooth add-consumer <模块> --topic <topic> [--engine kafka] [--kafka-group <g>]`
（生成 handler 文件 + core 词汇表常量 + Register 登记；`--engine` 非 redis 时连带
启用引擎接线，见 `docs/mq.md`「装配与裁剪」）。

## 依赖方向红线（topic 常量与发送函数落 core）

topic 常量与生产发送函数落 `modules/<模块>/internal/core`（词汇表消费与生产
共享）——**业务包不 import 面**（consumer 是面、core 是业务包，反向即
archtest 红线）：

```go
// modules/example/internal/core/topics.go
const TopicTest = "test"   // NOTE: 新 topic 常量加在此处之前

// modules/example/internal/core/producer.go（发送范本）
func PublishTest(ctx context.Context, data []byte) error {
    producer, err := mqhelper.GetProducer()
    if err != nil {
        return xerror.Wrap(err, "example publish test: get producer failed")
    }
    return xerror.Wrap(producer.Produce(ctx, TopicTest, data), "example publish test: produce failed")
}
```

发送函数经 `mooth add-producer <模块> --topic <topic>` 生成（已存在复用）。

## 统一处理器接口

所有消费者使用 `mq.IHandler` 接口（`github.com/gomooth/mq`），可通过 `mq.FuncHandler` 将函数转为接口：

```go
// modules/example/consumer/test.go
var TestHandler mq.IHandler = mq.FuncHandler(func(ctx context.Context, msg mq.Message) error {
    slog.InfoContext(ctx, "example consumer receive", "queue", msg.Queue, "data", string(msg.Data))
    return nil
})
```

`mq.Message` 包含字段：`Data []byte`、`Queue string`，以及引擎专属访问器（如 `msg.KafkaGroup()`）。

**不要在模块内自建引擎/客户端**——引擎构造统一在 `internal/server/queuer/engines.go`
注册表（平台唯一 wiring 点；引擎启用/裁剪见 `docs/mq.md`「装配与裁剪」）。

## 注册入口（模块 Register 登记进 registry）

消费者经模块 `Register()` 方法以 `registry.Consumer` 登记（插消费者前插锚之前）：
`Engine` 字段声明该登记项挂哪条总线，运行期由 `[consumer].engine` 筛选接线：

```go
// modules/example/module.go
func (m *module) Register() {
    // 消费者示例：redis 引擎声明（引擎由 [consumer].engine 决定，业务处理在面 consumer/）
    registry.RegisterConsumer(registry.Consumer{
        Engine: "redis",              // ∈ redis / kafka / httpsqs / rabbitmq
        Topic:  core.TopicTest,       // 常量定义在 internal/core（不在面 consumer 包）
        Handle: mqhelper.BridgeHandler(consumer.TestHandler),
    })

    // NOTE: 新消费者登记加在此处之前
}
```

kafka 引擎的 consumer group 经 `Group` 字段传入（内部转 `mq.WithGroup()`）。

- 重试耗尽的落库（failed_listeners）由平台统一处理（**四引擎同一条路径**），重试策略取引擎缺省，模块无需自理；
  需要业务补偿时处理器实现 `mq.DeadLetterHandler` 并改经 `Handler` 字段登记（原始消息透传，`Handle` 形态不带引擎身份）
- `mqhelper.BridgeHandler`（平台适配器 `internal/mqhelper`）将 `mq.IHandler` 适配为
  registry 的归一化 Handle 签名——模块不再自带局部适配函数

## 消息生产者（internal/mqhelper）

```go
// internal/mqhelper
pusher, err := mqhelper.GetProducer() // 双返回值；[producer].engine 显式必填（未配置即报错）
if err != nil { ... }
err = pusher.Produce(ctx, core.TopicTest, []byte("message"))
```

生产者由 GetProducer 懒构造懒建连（拿到即可 Produce），生命周期由平台收口（全部运行器停止
之后统一关闭，含一次性命令形态），业务方勿自管。
