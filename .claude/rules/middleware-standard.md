---
paths:
  - "/internal/httpserver/**"
  - "/internal/registry/**"
  - "/modules/*/internal/middleware/**"
  - "/internal/server/*port/**"
---

# Middleware 归属规则

五类落点速查（协议级/单领域/端口面级/机制平台/跨模块）；完整叙述见 `docs/architecture.md`「middleware 归属」，面壳挂载纪律见 [api-standard.md](api-standard.md)「路由注册规则」。

## 归属表

| 性质 | 落点 |
|---|---|
| 协议级（所有端口/协议相关） | `internal/httpserver/` 入 Setup 链（更新链注释与 `setup_test.go` 形状断言） |
| 单领域（含面专属件） | `modules/<m>/internal/middleware/`（可子目录分面，先例 `internal/middleware/openapi/`：签名/鉴权）+ 挂载点 `Use`（面壳/域 router 挂载，配置门控） |
| 端口面级件（整面生效） | **随端口 setup closure 装配**（先于一切面路由注册——gin `Use` 只覆盖后续路由）：零模块依赖的落端口运行器包（先例 `internal/server/openapiport/middleware.go`）；带模块依赖的经 `registry.RegisterPortMiddleware(port, order, factory)` 注册、端口按（order, 注册序）稳定排序取挂（先例：公开路由 HTTP 缓存=OrderFeature；受保护路由的缓存件挂鉴权守卫链尾，不是面级件）。**顺序契约**：采集/遥测类用 `OrderCapture`（外层——缓存命中请求也落审计行，先例 audit 模块工厂：创建+启动 writer、flush 登记释放链、返回中间件——首个带生命周期的工厂形态）；功能类用 `OrderFeature`。模块面壳**禁**挂面级件 |
| 机制平台/实现模块 | 挂载点自挂模式，不设平台注入位 |
| 跨模块业务横切 | 先问 facade 只读服务**或组合件工厂**（契约见 account/facade.go 注释——只读查询 + 无状态组合件）；协议性才下沉 httpserver，否则是「模块间只准 facade」违例信号 |
