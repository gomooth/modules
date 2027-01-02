---
paths:
  - "/modules/*/openapi/**"
  - "/modules/*/internal/middleware/openapi/**"
  - "/internal/server/openapiport/**"
---

# OpenAPI 开发规则

OpenAPI 服务（端口 :8002）用于三方对接，认证体系与 HTTP 服务完全不同：使用 **AppID + 签名** 代替 JWT。端口选择规则（HTTP vs OpenAPI 对照表）见 [api-standard.md](api-standard.md)。

## OpenAPI 专属约定

| 维度 | 约定 |
|------|------|
| 中间件（域鉴权） | `modules/account/internal/middleware/openapi/`（Auth / AuthWithoutSign / SignDebug / Guard 组合单点；域 router 挂载；**跨模块消费一律经 `account.Facade.OpenapiAuth()/OpenapiAuthWithoutSign()/ParseOpenAPP()`**——archtest 守护红线：模块间只准 import 对方 facade 根包）；`Guard()` 链尾按 `[server.openapi.cache]` 挂 HTTP 缓存（恒按应用维度，取已验签上下文） |
| 中间件（面级件） | `internal/server/openapiport/middleware.go`（IP 限流 `50-S`）——**随端口 setupEngine 装配**（先于一切面路由，Redis 未启用降级直通；模块面壳禁挂面级件） |
| 错误码 | `11xxx`（定义于 `modules/account/internal/ecode`，新增按分类沿锚递增——模块码插后插锚下方，编号规则与锚方向见 [ecode-lang-standard.md](ecode-lang-standard.md)） |
| 响应格式 | 面 controller 与域鉴权中间件统一 `lang.NewResponse(ctx, true)` / account 模块内薄壳 `helper.NewResponse`（词条翻译，X-Language 生效，i18n 统一启用） |
| 上下文解析 | 跨模块用 `account.Facade.ParseOpenAPP(ctx)`（返回 Brief，无密钥）；模块内 `helper.ParseOpenAPP(ctx)` |
