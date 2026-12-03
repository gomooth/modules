# example 示例模块

ecode: 14xxx

示例模块是脚手架（mooth new-module）生成物的范本：演示定时任务、一次性命令、
redis 单引擎的消费者声明、internal/core 的任务体、消息词汇表与生产范本，
以及经 `account.UserBriefs` facade 只读消费其他模块。

- 定时任务：`example.simple`（*/10 * * * *，业务入口 internal/core）
- 命令：`example-simple`（-mode=cmd -cmd.name=example-simple -cmd.args=ver:v1）
- 消费者：redis（topic=test，常量 `core.TopicTest`）
- 生产：`core.PublishTest`（example-simple 容错调用示范）

## 与 mooth 生成基线的形态关系

本范本不是单次 `mooth new-module` 的原始输出，而是基线与追加命令的有意组合：
任务与命令取 new-module 出厂形态；消费者（`consumer/test.go`、`core.TopicTest`）
与生产范本（`internal/core/producer.go`）是 `mooth add-consumer`/`add-producer`
在既有模块上追加的形态，演示脚手架先建模块、再按需追加的能力。mooth 脚手架
仓的渲染基准快照（render golden，`testdata/golden/render/example`）才是纯
new-module 基线形态——含数据层与 `facade.go`/`migrate.go` 骨架、无追加产物；
本范本无表，未携带这部分骨架。两者形态差是设计意图而非漂移，对照 new-module
原始输出以渲染基准快照为准。
