# pkg/http/httpcontext

自定义 HTTP 请求上下文：`IHttpContext`（内嵌 `context.Context`）封装用户信息（`User`）、角色判断（`IsRole`）与上下文数据存取（`Set`/`StorageTo`），经 gin 请求链贯穿传递。

## 何时用 / 何时不用

面层 controller/service 取当前用户与角色时用：`httpcontext.Parse(ctx)` 从 gin 上下文解析。身份注入由 `pkg/http/middleware.HttpContext()` 与 JWT 鉴权件完成，业务代码不手工 `NewContext` 造请求上下文（测试/独立工具除外）。用户模型即 `User`（ID/Account/Name/Roles/IP/Extend），跨模块身份契约见 `shared/audit`。

## 陷阱

- `User()` 返回防御性拷贝，修改返回值不影响内部状态；`GetRoles`/`GetExtend` 同样返回副本，框架内只读高频场景可用 `RolesRef`（不可修改返回 slice）。
- `SetUser`/`Set` 只可在请求处理链中顺序调用，不可并发调用。

## 最小示例

```go
hctx, err := httpcontext.Parse(ctx) // ctx 为 *gin.Context 派生的请求上下文
if err != nil { /* 未注入自定义上下文 */ }
u := hctx.User()
if hctx.IsRole(roleAdmin) { /* 管理路径 */ }
hctx = hctx.Set("biz_key", v).StorageTo(ctx) // 变更继续透传
```

## 签名
`go doc -all github.com/gomooth/pkg/http/httpcontext`
