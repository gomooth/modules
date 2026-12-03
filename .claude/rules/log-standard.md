---
paths:
  - "/modules/**"
  - "/shared/**"
  - "/internal/**"
---

# 日志与链路规则

打印日志必须携带链路（trace 链路开启时行尾自动注入 `trace_id`/`span_id`）。
形态判据：**作用域内能拿到真实链路 ctx 就必须用 `slog.*Context(ctx, ...)`**；
拿不到（启动期/挂载期/生命周期，含挂载期降级 Warn 直通）用 plain `slog.Info`，
**禁止为凑形态包 `context.Background()`**（Background 无 span，包了也不带链路，徒增噪音）。

## 硬规则

- **自定义日志 helper（logf/包装 logger 等）必须透传 ctx 参数**——helper 丢 ctx 等于整条链路日志失明（先例：pkg/job logf 曾丢轮次 ctx 整族失链）。
- cron 轮次起止/重试/超时日志置于轮次 span 创建**之后**（轮次 ctx 在 `tracer.Start` 之后，ctx 才是链路）。
- MQ 消费 handler 用引擎传入的消息 ctx——引擎已提取 traceparent 建 span，勿自行提取；生产侧传 ctx 即自动传播（传播属链路注入、非日志形态）。
- 引擎级/循环级日志（消费循环自愈重启、锁跳过等注入缝场景）无轮次 ctx 可传时：plain + 注释说明为什么无 ctx 可带（先例：`defaultTryLock` 自注释——解锁不得用已取消的轮次 ctx）。
- 审计 writer 等异步批写聚合无单一请求 ctx：plain。

出站 HTTP 链路注入与 xclient、MQ 传播口径见 `docs/notes.md`「出站 HTTP 调用」；`[app.trace]` 配置（`sample_ratio` 缺省 0.0 坑、不热重载）见 `docs/configuration.md`「链路追踪」。
