# pkg/http/middleware

Gin 中间件集合：上下文注入（`HttpContext`）、跨域（`CORS`）、JWT 鉴权（`JWTWith`/`JWTStatefulWith`/`JWTStatefulWithout`）、限流（`IPRateLimit`/`RateLimit`/`DynamicRateLimit`）、XSS 过滤（`XSSFilter`）、HTTP 响应缓存（`HttpCache`）、会话（`Session*`）、RESTFul 检测（`RESTFul`）、HTTP 日志（`HttpLogger`/`HttpPrinter`）、幂等键（`Idempotency`）、角色控制（`WithRole`/`RoleFunc`）。挂载顺序与面级件约定见 `.claude/rules/middleware-standard.md`。

## 何时用 / 何时不用

路由组挂鉴权/限流/过滤件时用；模块侧经 registry 登记面级件而非散挂（本仓的机制），本包是这些件的实现面。JWT 配置（密钥、leeway、静默模式）传 `func(*jwt.Option)`，见 jwt 篇；XSS 策略常量在 `pkg/http/xss`。

## 陷阱

- `HttpPrinter` 面向调试、不做敏感字段脱敏；生产链路用 `HttpLogger`（`RedactEnabled`/`SensitiveFields` 可配）。
- 限流默认 fail-closed（存储错误返回 500）；软保护诉求用 `WithRateLimitFailOpen`。幂等件 Redis 故障恒 fail-open（放行 + Warn，重复副作用自担）。
- CORS：`AllowCredentials=true` 且 origin 通配会输出 CSRF 警告；`WithCORSMaxAge` 默认 12 小时。
- `XSSFilter` 默认自动跳过密码类字段（password/newPwd 等）；路由策略按「路由包含该字符串」匹配，注意误匹配。
- 幂等件在途键 TTL 缺省 30s，handler 可能超过 30s 时显式 `WithIdempotencyInflightTTL` 调大。

## 最小示例

```go
r.Use(middleware.HttpContext(), middleware.CORS())
r.Use(middleware.XSSFilter(middleware.WithXSSGlobalPolicy(xss.PolicyStrict)))

rg := r.Group("/user",
    middleware.JWTWith(secret, toRole, jwt.WithLeeway(30*time.Second)),
    middleware.WithRole(roleMember),
)
rg.POST("/items", ctl.Create)
```

## 高频签名

```go
func CORS(opts ...cors.Option) gin.HandlerFunc
func HttpContext() gin.HandlerFunc
func JWTWith(secret []byte, roleConvert httpcontext.ToRole, opts ...func(*jwt.Option)) gin.HandlerFunc
func JWTStatefulWith(secret []byte, roleConvert httpcontext.ToRole, store jwt.StatefulStore, opts ...func(*jwt.Option)) gin.HandlerFunc
func JWTStatefulWithout(secret []byte, roleConvert httpcontext.ToRole, opts ...func(*jwt.Option)) gin.HandlerFunc
func XSSFilter(opts ...mxss.Option) gin.HandlerFunc
func HttpCache(opts ...httpcache.Option) gin.HandlerFunc
func HttpCacheWithCloser(opts ...httpcache.Option) (gin.HandlerFunc, func() error)
func HttpLogger(opt HttpLoggerOption) gin.HandlerFunc
func HttpPrinter(log *slog.Logger) gin.HandlerFunc
func RESTFul(version string) gin.HandlerFunc
func RESTFulWithIgnores(version string, ignorePaths ...IgnorePath) gin.HandlerFunc
func IPRateLimit(limiter *limiter.Limiter, opts ...RateLimitOption) gin.HandlerFunc
func DynamicRateLimit(keyFn func(*gin.Context) string, limiter *limiter.Limiter, opts ...RateLimitOption) gin.HandlerFunc
func Idempotency(client *redis.Client, opts ...IdempotencyOption) gin.HandlerFunc
func WithRole(role httpcontext.IRole, roles ...httpcontext.IRole) gin.HandlerFunc
func RoleFuncAbort(handler gin.HandlerFunc, role httpcontext.IRole, roles ...httpcontext.IRole) gin.HandlerFunc
func Session(keyPairs, secret string, opt SessionOption) gin.HandlerFunc
func DisableHttpLogger(c *gin.Context)
```

## 签名
`go doc -all github.com/gomooth/pkg/http/middleware`
