# 文档索引（按需加载）

| 文档 | 内容 | 何时读 |
|------|------|--------|
| [module-creation.md](module-creation.md) | 从 clone 到第一个业务闭环的完整旅程：命令序列、决策流（数据先行）、三道关卡、体检与退役 | 从零创建第一个业务模块 |
| [architecture.md](architecture.md) | 目录结构、依赖方向、分包聚合判据、生命周期、事务经 ctx 携带、import 白名单 | 改结构/加模块/动装配/挪包 |
| [configuration.md](configuration.md) | 配置段说明（三端口/会话隔离/模块段/多源与热重载） | 改配置、调端口 |
| [mq.md](mq.md) | MQ 引擎矩阵、装配与裁剪、rabbit 语义、失败闭环命令 | 接入/裁剪 MQ 引擎 |
| [deployment.md](deployment.md) | systemd/Docker、健康检查、生产清单、CI 接入、云日志接入 | 部署、发版 |
| [notes.md](notes.md) | 安全警告、常见陷阱、性能提醒、扩展点 | 写业务代码前过一遍 |

模块内部约定（面/能力包/facade/ecode 号段）见各模块 README 与 `.claude/rules/`。

- [成品模块安装](module-market.md) —— 市场仓 rbac 等成品模块的安装/配置/接入范式
- [模板升级](upgrade-template.md) —— 使用者经 `mooth upgrade-template` 升级平台壳（三方合并护本地修改）
