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

## middleware 归属

| 性质 | 落点 |
|---|---|
| 协议级（所有端口/协议相关） | `internal/httpserver/` 入 Setup 链（更新链注释与 `setup_test.go` 形状断言） |
| 单领域（含面专属件） | `modules/<m>/internal/middleware/`（可子目录分面，先例 `internal/middleware/openapi/`：签名/鉴权）+ 挂载点 `Use`（面壳/域 router 挂载，配置门控） |
| 端口面级件（整面生效） | **随端口 setup closure 装配**（先于一切面路由注册——gin `Use` 只覆盖后续路由）：零模块依赖的落端口运行器包（先例 `internal/server/openapiport/middleware.go`）；带模块依赖的经 `registry.RegisterPortMiddleware(port, order, factory)` 注册、端口按（order, 注册序）稳定排序取挂（先例 HTTPCache=OrderFeature）。**顺序契约**：采集/遥测类用 `OrderCapture`（外层——缓存命中请求也落审计行，先例 audit 模块工厂：创建+启动 writer、flush 登记释放链、返回中间件——首个带生命周期的工厂形态）；功能类用 `OrderFeature`。模块面壳**禁**挂面级件 |
| 机制平台/实现模块 | 挂载点自挂模式，不设平台注入位 |
| 跨模块业务横切 | 先问 facade 只读服务**或组合件工厂**（契约见 account/facade.go 注释——只读查询 + 无状态组合件）；协议性才下沉 httpserver，否则是「模块间只准 facade」违例信号 |

## 迁移所有权

表的所有者（模块/平台 store）经 `registry.RegisterMigration` 自登记 AutoMigrate——模型即 DDL 权威，无迁移侧副本；统一走 `database.AutoMigrateWithComment`（禁外键、索引自动命名、sqlite 可移植 tag，见 `repository-standard.md`）。
