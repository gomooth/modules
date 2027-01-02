---
name: family-api
description: 何时使用：要用 gomooth 家族包（framework/pkg/mq/utils/xerror/locker）实现通用能力时——缓存、重试、校验、查询构建、分页、游标、排序、错误分类、数据库连接、事务、日志、遥测、JWT、会话、中间件、CORS、XSS、HTTP 缓存、SSE、出站 HTTP、任务、存储、ID 生成、切片、锁、分布式锁、错误码、响应模型、消息队列、消费、生产、引擎、死信、延迟、幂等、Kafka、RabbitMQ、Redis Stream、HTTPSQS；或用户提到家族包、gomooth、dbquery、dbrepo、locker、xerror、framework、pkg 工具库。本技能是「需求 → 包 → 篇」的决策索引与陷阱清单，签名一律 go doc 现查。
---

# gomooth 家族包能力索引

本仓通用能力先取家族包现成件（模块只承载带业务语义的实现）。本技能回答：这个需求该用哪个包、边界在哪、已知陷阱是什么。模块侧选型前先查下表；单包细节进 `references/` 对应篇。

## 签名现查（先读这条）

所有 API 签名一律现查，**references 不承载全量签名**（零漂移）：

```bash
go doc -all github.com/gomooth/<repo>/<pkg>
```

版本以本仓 go.mod 为准；家族版本不变输出不变。仅 dbquery、dbrepo、jwt、middleware、mq、xerror 六个高频篇附「高频签名」速查，兜底无 Bash 环境的场景。

## 决策索引

### framework（github.com/gomooth/framework）

| 需求 | 包 | references |
|---|---|---|
| 应用生命周期（注册/启动/优雅关闭/健康检查） | app | references/framework/app.md |
| 通用命名空间缓存（自动续期/容量上限） | cache | references/framework/cache.md |
| 进程内 TTL store（gocache 适配器） | cache/memstore | references/framework/cache_memstore.md |
| 数据库查询结果缓存（Tag 失效） | dbcache | references/framework/dbcache.md |
| 数据库错误分类（唯一/外键/非空冲突） | dberror | references/framework/dberror.md |
| 多命名数据库连接注册表 | dbmanager | references/framework/dbmanager.md |
| 查询构建（过滤/排序/分页/游标） | dbquery | references/framework/dbquery.md |
| DAO/Searcher/事务（CRUD、分页、RunInTx） | dbrepo | references/framework/dbrepo.md |
| 数据库连接建立/重建 + sqlite 方言 | dbutil（含 dbutil/sqlite） | references/framework/dbutil.md |
| 日志器（console/file/采样/分割） | logger | references/framework/logger.md |
| 模块生命周期协议/facade 契约基座 | module | references/framework/module.md |
| 分页/排序参数原语（游标、页大小钳制） | pager | references/framework/pager.md |
| Redis 连接管理（按名注册/取用/统一关闭） | redismanager | references/framework/redismanager.md |
| 通用重试（退避策略） | retry | references/framework/retry.md |
| 遥测三信号统一入口（trace/metric/log） | telemetry | references/framework/telemetry.md |
| 结构体校验 | validator | references/framework/validator.md |

### pkg（github.com/gomooth/pkg）

| 需求 | 包 | references |
|---|---|---|
| 请求上下文/用户身份与角色 | http/httpcontext | references/pkg/httpcontext.md |
| 通用请求/响应模型（分页参数、基础响应字段） | http/httpmodel | references/pkg/httpmodel.md |
| JWT 签发/解析/有状态会话/refresh | http/jwt | references/pkg/jwt.md |
| JWT 状态存储（Redis 单端/多端） | http/jwt/jwtstore | references/pkg/jwtstore.md |
| Gin 中间件（CORS/JWT/限流/XSS/HTTP 缓存/会话/幂等/日志/角色） | http/middleware | references/pkg/middleware.md |
| RESTFul 标准响应（分页头/错误码头/词条化） | http/restful | references/pkg/restful.md |
| SSE 事件流（响应头/帧/心跳/续传游标） | http/sse | references/pkg/sse.md |
| 出站 HTTP 客户端（链路注入/指标/重试） | http/xclient | references/pkg/xclient.md |
| XSS 策略常量与 bluemonday 策略 | http/xss | references/pkg/xss.md |
| 任务包装器（cron/命令、重试/超时/panic 恢复） | job | references/pkg/job.md |
| 文件存储（公开/私有、URL 生成、路径校验） | storage | references/pkg/storage.md |

### mq / utils / xerror / locker

| 需求 | 包 | references |
|---|---|---|
| 消息队列（生产/消费/引擎接线/死信/延迟/幂等；Kafka、RabbitMQ、Redis Stream、HTTPSQS） | mq 根包 + 四引擎仓 | references/mq/index.md |
| mq 公开子包速览（consume/types/retry/metrics/attempt_tracker/engine/logutil/traceutil） | mq 子包 | references/mq/subpackages.md |
| 字符串/切片/位运算/文件/ID 生成/用户/校验等工具 | utils | references/utils/index.md |
| 错误构造与分类、错误码（xcode/ecode） | xerror | references/xerror/index.md |
| 分布式锁（redislock 及助手） | locker | references/locker/index.md |

## 与 rules/docs 的分工

本技能只承载**API 面、包边界与陷阱**；使用约定在 rules 与 docs，指向不重复：

- MQ 消费/生产约定：`.claude/rules/consumer.md` 与 `docs/mq.md`
- DB 缓存层约定：`.claude/rules/repository-cache-standard.md`
- JWT/会话约定：`.claude/rules/jwt.md`
- DAO/Searcher 用法与零值 DAO：`.claude/rules/repository-standard.md`
- 中间件挂载约定：`.claude/rules/middleware-standard.md`
- 任务登记与 core 组织：`.claude/rules/job-cron.md`；日志规范：`.claude/rules/log-standard.md`

「家族优先」的正向约束见 `.claude/rules/coding-standard.md`；陷阱与示例随发现追加进对应篇，不在此处展开。
