---
paths:
  - "/internal/**"
  - "/modules/**"
  - "/shared/**"
---

# 分包与聚合规则

新包落位、挪包、聚合犹豫时按以下判据裁决。依据与案例见 `docs/architecture.md`「分包与聚合判据」。

## 分层判据

包的目录层级不得高于它的**任何一个**消费者——目录树是依赖图的投影，读者从树读出「谁在下」。降层才能被上层引用（langstore 归平台层而非 shared/lang/internal 即此判据）。

## 聚合判据

- 聚合的理由是**共享抽象/共享机制**（同一机制多形态、同一抽象多实现）
- 仅共享底层依赖（都 import gorm）**不构成**聚合理由——技术分类聚合 = dao god-package 反模式
- rule of three：两处重复容忍，第三处出现才提取共享内核

## 机制层与形态层分立

- 机制（被消费的通用能力，如 `httpserver`）独立成包，位于消费者子树之下
- 形态（`-mode` 选项）按运行形态聚合（`server/` 五包与五个 `-mode` 值一一对应）
- 不合并：机制混进形态树 = 目录谎报层级

## 子树分组触发线

- 根 `internal/` 下同类前缀包 ≥2 → 分子树（先例 `internal/store/`）
- 模板仓现在做（克隆者看最终形态）；模块自有持久化放 `modules/<m>/internal`，不进 `internal/store`

## middleware 与迁移归属

middleware 五类落点速查见 [middleware-standard.md](middleware-standard.md)（编辑 middleware/httpserver/registry/端口路径时自动注入）；迁移所有权（AutoMigrate 自登记、模型即 DDL 权威）见 [repository-standard.md](repository-standard.md)「迁移所有权（分布式）」。
