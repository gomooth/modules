# pkg/http/jwt/jwtstore

`jwt.StatefulStore` 的 Redis 实现：`NewSingleRedisStore`（单客户端——一个用户只能登录一个客户端，旧客户端被踢）与 `NewMultiRedisStore`（多端并存）；键前缀与 token 存储哈希函数可配。

## 何时用 / 何时不用

有状态 JWT（可撤销会话、滑动过期）需要 token 状态落 Redis 时用；构造结果传给 `jwt.NewTokenBuilder(...).WithStatefulStore(store)` 与 `middleware.JWTStatefulWith`。会话键空间按端口隔离（Redis DB 区分），配置口径见 `.claude/rules/jwt.md`。

## 陷阱

- refresh token 存储用独立前缀（如 `jwt:refresh:`）与访问会话键空间隔离，两族 `With*KeyPrefix` 缺省分别为 `jwt:single:`/`jwt:multi:`。
- 单客户端形态踢旧会话是隐式行为，依赖「一端在线」的业务语义时选 `NewSingleRedisStore`。
- token 落库前经 `HashFunc` 摘要（缺省 SHA256，`jwt.DefaultHashFunc`）；从明文存量迁移期间用 `jwt.IdentityHash`。

## 最小示例

```go
store := jwtstore.NewSingleRedisStore(client,
    jwtstore.WithSingleKeyPrefix("jwt:single:"),
)
// 签发：jwt.NewTokenBuilder(secret, user).WithStatefulStore(store).Build()
// 校验：middleware.JWTStatefulWith(secret, toRole, store, jwt.WithIdleTTL(2*time.Hour))
```

## 签名
`go doc -all github.com/gomooth/pkg/http/jwt/jwtstore`
