# MQ 引擎（五仓家族）

## 引擎矩阵

| 引擎 | 消费 | 生产 | 驱动仓 | 备注 |
|---|---|---|---|---|
| redis | ✅（默认 `[consumer].engine`） | ✅ | `github.com/gomooth/mq-redis` | 键名 `queue:<topic>` |
| kafka | ✅ | ✅ | `github.com/gomooth/mq-kafka` | group 经 `Group` 字段；重试队列落 redis |
| httpsqs | ✅ | ✅ | `github.com/gomooth/mq-httpsqs` | |
| rabbitmq | ✅ | ✅ | `github.com/gomooth/mq-rabbit` | v1 语义见下 |

统一接口与共享内核在根仓 `github.com/gomooth/mq`（接口 re-export 面 + types/
retry/metrics/trace 等公开内核包——公共契约，变更需根仓发版）。

## 装配与裁剪

- **消费引擎**由 `[consumer].engine` 决定（redis 默认），引擎名非法或地址未配置
  启动报错不静默空转（守护测试：`TestStartRejectsUnknownEngine`、`TestBuildUnknownEngine`、`TestRedisEngineWired`、`TestNonRedisEnginesNotWiredByDefault`）；
- **生产引擎**由 `[producer].engine` 显式必填（无缺省——未配置即报错，防存量
  kafka 部署静默切引擎）（守护测试：`TestGetProducerNoEngine`、`TestGetProducerWithoutAddrs`）；
- 引擎 wiring 全仓唯一集中地：`internal/server/queuer/engines.go`（消费与生产
  的注册表都在此）；
- 失败落库（failed_listeners/failed_jobs 表）四引擎统一注入（平台 failedstore），模块消费
  失败可查可重放（见下「失败闭环」）（守护测试：`TestFailedSaverForBindsJobName`、`TestSaveListenerFailureRoundtrip`、`TestSaveJobFailureRoundtrip`）。

### 引擎启用主路径：mooth 连带启用

模板默认只接线 redis；用其他引擎新增消费者/生产者时经 mooth 脚手架自动连带启用（未守护——mooth 仓域行为）：

```bash
mooth add-consumer order --topic order.created --engine kafka --kafka-group order-recorder
mooth add-producer order --topic order.created --engine kafka
```

`--engine` 非 redis 且模板仓未接线该引擎时，mooth 自动完成（以 kafka 为例）：
`go get github.com/gomooth/mq-kafka@latest`（require 驱动仓，取最新发版；需要复现性时自行钉 tag）+ engines.go 消费/生产两个
注册块（锚点前插入）+ `go mod tidy` + `storage/config/config.toml` 与
`config.example.toml` 追加 `[consumer.kafka]`/`[producer.kafka]` 配置段。完成后
固定闭环：`go build ./... && go test ./...`。

**只接线不切引擎**：`[consumer].engine` / `[producer].engine` 是部署决策，
mooth 不替你切换——需自行修改配置（producer 段显式必填）。

### 引擎裁剪（克隆者）

不用某引擎：删 `internal/server/queuer/engines.go` 对应注册块 +
`go mod tidy`，该驱动仓及其独占依赖（如 sarama 一族）整个从构建与
go.mod 消失。

### 手工接线（附录：不经 mooth 时）

四步（以 kafka 为例，其余引擎同构、字段见 `internal/config` 的
consumerConfig/producerConfig）：

1. `go get github.com/gomooth/mq-kafka@latest`（取最新发版）；
2. engines.go 消费注册块插在「新消费引擎注册块」NOTE 锚之前
   （import 行 `mqkafka "github.com/gomooth/mq-kafka"`）：

   ```go
   mqhelper.RegisterEngine("kafka", func() (mq.IConsumeServer, error) {
       return mqkafka.NewEngine(mqkafka.EngineConfig{
           Addrs:         config.Current().Consumer.Kafka.Addrs,
           FailedHandler: failedHandler,
       })
   })
   ```

3. 生产注册块插在「新生产引擎注册块」NOTE 锚之前：

   ```go
   mqhelper.RegisterProducer("kafka", func() (mq.IProducer, error) {
       kc := config.Current().Producer.Kafka
       return mqkafka.NewProducer(mqkafka.ProducerConfig{Addrs: kc.Addrs})
   })
   ```

4. `go mod tidy` + 两个配置文件补段：`[consumer.kafka]`（addrs）与
   `[producer.kafka]`（addrs），键见引擎矩阵各驱动仓文档。

## rabbitmq v1 语义

（本节语义属驱动仓域（未守护）——模板侧仅接线与裁剪。）

- 寻址：`dest` = queue 名，经默认交换机（direct 语义，declare 即隐式绑定
  routing key=queue 名）；自定义交换机经 `[consumer].rabbitmq.exchange` /
  `[producer].rabbitmq.exchange`；
- 重试：仅 `RetryModeSync`（handler 内重试）；`RetryModeRequeue` 显式不支持
  ——Nack(requeue) 立即重投（无延迟），与 kafka/redis 的延迟 requeue 语义不同，
  后续版本再评估延迟死信方案；
- 断线自重连：连接工厂 + backoff 重 Dial + 重新声明/订阅（消费侧自动，生产侧
  单次重建重试）。

## 失败闭环（cmd 命令，不做 admin 面）

```bash
./main -mode=cmd -cmd.name=failed:list   -cmd.args=target:listeners,page:1,size:20
./main -mode=cmd -cmd.name=failed:replay -cmd.args=target:listeners,id:12
./main -mode=cmd -cmd.name=failed:replay -cmd.args=target:jobs,name:example.simple
./main -mode=cmd -cmd.name=failed:mark   -cmd.args=target:listeners,id:12,compensated:true
./main -mode=cmd -cmd.name=failed:mark   -cmd.args=target:jobs,id:8,compensated:true
```

- replay 的生产者**按 `[consumer].engine` 构造**（消费方在哪条总线就投回哪条，
  与 `[producer].engine` 独立、两段不一致也不投错）（守护测试：`TestReplayListenerUsesConsumerEngine`、`TestReplayListenerRealProducer`）；
- job 重放按 JobName 从 registry 取当前 Run 闭包重触发（**存量** failed_jobs
  记录的 JobName 为常量 `crontab.funcJob` 的不可按名重放，只保增量）（守护测试：`TestReplayJobTriggersByName`、`TestFailedSaverForBindsJobName`）；
- 不做自动重试/自动重放：毒消息防重放风暴，人工确认是前置（反目标）。
  查询与人工处置命令族（守护测试：`TestListAndMarkListenerFailures`、`TestRunMarkJobs`、`TestRunMarkAndListBasic`）。

## 生产端使用（业务代码）

```go
pusher, err := mqhelper.GetProducer()   // [producer].engine 显式必填；懒构造单例
if err != nil { ... }
err = pusher.Produce(ctx, "topic-name", []byte("message"))
```

懒构造单例与显式必填（守护测试：`TestGetProducerLazySingleton`）；生命周期由 queuer 运行器 Shutdown 统一收口，业务方勿自管（守护测试：`TestQueuerShutdownReleasesProducer`、`TestGetProducerAfterShutdown`）。
