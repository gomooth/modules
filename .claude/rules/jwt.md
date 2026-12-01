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

**禁止** `jwtstore.NewMultiRedisStore(global.SessionStoreClient)` 之类直接构造——那会绕过端口隔离。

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
- 响应头返回：`rru.SetHeader(jwt.TokenHeaderKey, token.AccessToken)`

## 中间件（路由组挂载，见各面路由文件）

组合单点在 `modules/account/internal/helper/guard.go`（openapi 面在 `internal/middleware/openapi/guard.go`）——**单实现双出口**：

- **account 模块内**（自有面/域）：用 `helper.AdminGuard()/UserGuard()` 单点
- **其他模块**（跨模块，R2 只准 facade 根包）：用 `account.Facade.AdminGuard()/UserGuard()`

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
jwtOpt := helper.JWTOption(refresh) // refresh=true 时 12 小时续期窗口
user, err := jwt.ParseJWTUser(c, jwtOpt)
```

## 注销

清理服务端 store（用端口对应的 store，Clean 只影响本端口会话）：

```go
if err := helper.AdminStatefulStore().Clean(ctx, owner.GetID()); err != nil { ... }
```

## 当前用户解析

```go
owner := helper.UserFromContext(ctx) // *httpcontext.User
if owner.GetID() == 0 { return xerror.NewXCode(xcode.Unauthorized) }
```
