---
paths:
  - "/modules/*/userapi/**"
  - "/modules/*/adminapi/**"
---

# JWT 与角色约定

用户端/管理端端口使用 **JWT + 有状态存储 + 角色** 的认证体系，两端**鉴权与键空间独立**。三方开放面走 AppID + 签名，不用 JWT，见 [openapi.md](openapi.md)。

## 角色系统

角色权威定义在 `modules/account/internal/attr/role.go`（`account.Role`，`uint8`），跨模块经 facade 只读出口使用：

```go
account.RoleUser   // 用户（0）
account.RoleSuper  // 超级管理员（1）
attr.NewRole(str)            // 字符串 → Role（模块内）
attr.NewRoleFromGenre(genre) // uint8 → Role
attr.Role2Genre(role)        // Role → uint8
```

**注意**：超级管理员是 `RoleSuper`（非 RoleAdmin）。管理端路由组用 `middleware.WithRole(attr.RoleSuper)` 守卫，用户端用 `middleware.WithRole(attr.RoleUser)`。

## 会话 store（端口隔离，勿直接共用）

两端各自用**独立的 store 构造器**（Redis DB：user=10 / admin=11——同一用户两端登录互不顶号、注销不连坐）：

```go
// modules/account/internal/helper/session_store.go
helper.AdminStatefulStore() // 管理端：多地登录（MultiRedisStore，DB11）
helper.UserStatefulStore()  // 用户端：单端登录（SingleRedisStore，DB10）
```

会话 store 一律经模块 helper 构造（`helper.UserStatefulStore()` / `helper.AdminStatefulStore()`，连接取用与 11011 折算集中一处）；端口隔离由连接名 `session:user`/`session:admin` 承载。

## Token 创建（service 能力包内）

```go
tk, err := jwt.NewTokenBuilder(
    []byte(global.Config().App.Secret),
    httpcontext.User{ID: user.ID, Account: user.Account, Name: user.Nickname, Roles: roles},
).
    WithIssuer(global.Config().App.ID).
    WithExpiration(24 * time.Hour).
    WithStatefulStore(store). // 上面端口对应的 store
    Build()
tokenStr, err := tk.ToString(ctx)
```

- 密钥来自 `global.Config().App.Secret`（生产环境必须改为强随机值）
- **会话双窗口（滑动过期）**：`.WithExpiration(helper.SessionAbsoluteTTL)`（绝对上限，到期强制重登）+ `.WithIdleTTL(helper.SessionIdleTTL)`（空闲超时，受保护路由命中即顺延）——两端与 guard 接线配同值（常量在 `helper/jwt_option.go`，项目按安全策略调整后重启）
- 凭证头约定：请求侧经 **`Authorization: Bearer <token>`**（标准头，`jwt.AuthorizationValue` 构造）；登录 token 经**响应 body** 返回（`accessToken` 字段，OAuth token 端点惯例），响应侧不占用 Authorization（RFC 9110 定义其为请求头语义）；有状态会话续期走滑动顺延**零回发**（token 恒不变）；读侧提取一律用 `jwt.AuthorizationToken(c)`（与构造侧对仗：scheme 大小写不敏感、仅 Bearer，非 Bearer 或裸值视为无凭证），**禁止手写同语义私有副本**——`ParseJWTUser` 不回传 token 原串，需要原串（如 stateful `Check`）时直接取用

## 中间件（路由组挂载，见各面路由文件）

组合单点在 `modules/account/internal/helper/guard.go`（openapi 面在 `internal/middleware/openapi/guard.go`）——**单实现双出口**：

- **account 模块内**（自有面/域）：用 `helper.AdminGuard()/UserGuard()` 单点
- **其他模块**（跨模块，模块间只准 import 对方 facade 根包）：用 `account.Facade.AdminGuard()/UserGuard()`

改端口安全策略只动 guard 单点，勿在路由处内联重复：

```go
// account 模块内（管理端 RESTFul+JWT+RoleSuper，多地登录）
ra := router.Group(facepath.Prefix("admin", "account"), helper.AdminGuard()...)
```

```go
// 其他模块的面壳/域 router（用户端 RESTFul+JWT+RoleUser，单端登录）
protected := router.Group(facepath.Prefix("user", "order"), account.Facade.UserGuard()...)
```

公开接口（如登录 `/admin/account/auth/tokens`、`/user/account/auth/tokens`）不加这两个中间件；mooth TEMPLATE_LAYOUT_V6 起面壳前缀经 facepath、预建公开组与受保护组，gen-api 默认挂 `protected`（显式公开走 `--public` 挂公开组，旧形态面壳触发升级门禁）。

## JWT 解析选项与续期

```go
// modules/account/internal/helper/jwt_option.go
jwtOpt := helper.JWTOption() // 复析场景（refresh token 宽松解析；守卫链尾与 HTTP 缓存的身份直接取上下文）
tk, err := jwt.ParseRefreshTokenLoose(in.RefreshToken, jwtOpt)
```

会话形态经 `[app].session_mode` 配置切换（缺省 **stateless**、非法取值启动报错、改后需重启）：
- **stateless（默认）**：无状态 access（`[app].access_token_ttl` 整数秒、默认 30 分钟，经 `helper.AccessTokenTTL()` 读取、启动期定形改后需重启；guard 走 `middleware.JWTWith` 纯校验）+ refresh token（7d 一次性轮换、独立 `jwt:refresh:` 键空间、`POST /tokens/refresh` 刷新端点凭其自身认证，重放触发族吊销）；用户面软单端（新登录 Clean 旧 refresh）
- **stateful**：有状态滑动过期——guard `JWTStatefulWith`+`jwt.WithIdleTTL`（Check 命中即 `StatefulStore.Touch` 顺延，token 恒不变零回发）
- **升级注意（v0.9.x→v0.10）**：缺省形态翻转为 stateless，且无状态 guard 拒有状态 token——升级部署即全员强制重登（键空间独立≠会话延续）

## 注销

清理服务端 store（用端口对应的 store，Clean 只影响本端口会话；无状态形态下登出只吊销 refresh——已签发的 access 到期前仍可通过验签，残留窗口上限即 `[app].access_token_ttl` 加验签宽限（30 秒），需即时失效改用 stateful；管理端禁用/删除/移除 super 角色时另有软撤销通道：`helper.BlockAdminUser` 打短期封禁标记（TTL = access 寿命 + 验签宽限），无状态链 `blockedUserGuard` 命中即 401——依赖 Redis，未装配或瞬断按未封禁降级，只覆盖管理端会话；被降权用户在标记 TTL 内重新登录也会被同一标记挡在管理端外（标记按用户 id、不分新旧 token），属有意的安全取舍）：

```go
if err := helper.AdminStatefulStore().Clean(ctx, owner.GetID()); err != nil { ... }
```

## 当前用户解析

```go
owner := helper.UserFromContext(ctx) // *httpcontext.User
if owner.GetID() == 0 { return xerror.NewXCode(xcode.Unauthorized) }
```
