# example 示例模块

ecode: 10xxx

示例模块是脚手架（mooth new-module）生成物的范本：演示定时任务、一次性命令、
redis 单引擎的消费者声明、internal/core 的消息词汇表与生产范本，
以及经 `account.UserBriefs` facade 只读消费其他模块。

- 定时任务：`example.simple`（*/10 * * * *）
- 命令：`example-simple`（-mode=cmd -cmd.name=example-simple -cmd.args=ver:v1）
- 消费者：redis（topic=test，常量 `core.TopicTest`）
- 生产：`core.PublishTest`（example-simple 容错调用示范）
