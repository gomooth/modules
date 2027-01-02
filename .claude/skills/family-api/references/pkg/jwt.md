# pkg/http/jwt

JWT 签发与解析：`TokenBuilder` 链式构造（含有状态 store、滑动过期 `WithIdleTTL`、refresh 类型），`ParseTokenWithGinAndOption` 等解析族；`Option` 经 `NewOption` + `With*` 配置（leeway、legacy 密钥轮换、静默模式、query 通道白名单）。约定与中间件接线见 `.claude/rules/jwt.md`；有状态 store 见 jwtstore 篇。

## 何时用 / 何时不用

登录签发、鉴权解析、refresh 换发都用本包；Gin 中间件形态在 `pkg/http/middleware.JWTWith/JWTStatefulWith`（本包不挂路由）。`AuthorizationToken` 供未经 JWT 中间件解析的公开路由独立取凭证；`ParseRefreshToken` 校验「签名 + 类型 + store 有效」三件，分步组合用 `ParseRefreshTokenLoose`。

## 陷阱

- refresh token 解析侧拒绝作为访问凭证；签发 refresh 必须 `WithStatefulStore`（可撤销），经 `ParseRefreshToken` 校验。
- 滑动过期两端配同值：签发侧 `TokenBuilder.WithIdleTTL` 控制落库 TTL 封顶，校验侧 `jwt.WithIdleTTL` 控制顺延；零值表示不启用。
- `WithAllowQueryStringToken` 的 paths 白名单为空 = 全局开放（打印安全警告）；仅白名单路径可经 query 传 token。
- `WithLeeway` 默认 30s（分布式环境推荐 ≥30s）；密钥轮换用 `WithLegacySecrets`（先 Secret 后依次尝试 legacy）。
- 静默模式（`WithSilentMode(true)`）下解析失败返回零值 User 而非错误。

## 最小示例

```go
opt := jwt.NewOption(secret, toRole, jwt.WithLeeway(30*time.Second))
_, itok, err := jwt.ParseTokenWithGinAndOption(ctx, opt) // 鉴权解析

tok, err := jwt.NewTokenBuilder(secret, user).
    WithExpiration(24 * time.Hour).
    WithStatefulStore(store).
    Build()
tokenStr, err := tok.ToString(ctx)
```

## 高频签名

```go
func NewOption(secret []byte, roleConvert httpcontext.ToRole, opts ...func(*Option)) *Option
func NewTokenBuilder(secret []byte, user httpcontext.User) *TokenBuilder
func ParseTokenWithGinAndOption(ctx *gin.Context, opt *Option) (string, IToken, error)
func ParseTokenWithSecret(ctx *gin.Context, secret []byte, legacySecrets ...[]byte) (string, IToken, error)
func ParseRefreshToken(ctx context.Context, tokenStr string, opt *Option, store StatefulStore) (IToken, error)
func ParseRefreshTokenLoose(tokenStr string, opt *Option) (IToken, error)
func AuthorizationToken(ctx *gin.Context) string   // 解析 Authorization 头（仅 Bearer）
func AuthorizationValue(token string) string       // 构造 "Bearer <token>"
func GenerateSecret(size int) []byte               // 测试/开发用随机密钥
func WithLeeway(d time.Duration) func(*Option)
func WithIdleTTL(d time.Duration) func(*Option)
func WithSilentMode(enabled bool) func(*Option)
func WithLegacySecrets(secrets ...[]byte) func(*Option)
func WithSigningMethods(methods ...string) func(*Option) // 默认 ["HS256","HS384","HS512"]
func WithAllowQueryStringToken(enabled bool, paths ...string) func(*Option)
// TokenBuilder：WithExpiration / WithIdleTTL / WithStatefulStore / WithTokenType / WithIssuer / WithExtendData / Build
// IToken：GetUser / IsStateful / IsExpired / TokenType / Refresh / ToString
```

## 签名
`go doc -all github.com/gomooth/pkg/http/jwt`
