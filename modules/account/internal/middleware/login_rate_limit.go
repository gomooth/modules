package middleware

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"
	goredis "github.com/redis/go-redis/v9"
	"github.com/ulule/limiter/v3"
	"github.com/ulule/limiter/v3/drivers/store/memory"
	limitredis "github.com/ulule/limiter/v3/drivers/store/redis"

	"server-api/internal/global"
)

const (
	// loginRateMaxBodyBytes 账号提取的 body 预读上限（1MB）：登录为公开
	// 预认证端点，本件自有上限比端口全局链的请求体上限（[server].max_body_bytes，
	// 缺省 10MiB）在缺省配置下更小、不随它变化——超长 body 不全量缓冲。
	loginRateMaxBodyBytes int64 = 1 << 20
)

// LoginRateLimit 构造登录防爆破两级限流中间件（挂登录公开组，组内
// /tokens 与 /tokens/refresh——刷新端点同受 IP 级限流覆盖，防刷新爆破）：
//   - 键1 "ip:"+ClientIP：IP 维度总量兜底（默认 10/min）
//   - 键2 "acct:"+ClientIP+"|"+账号：账号维度精限（默认 5/min）；body 无
//     account 字段/解析失败回退纯 IP 键——同 IP 共享计数（fail-safe，
//     缺字段不构成限流旁路）
//
// 机制复用 pkg DynamicRateLimit + ulule store 双形态：Redis 启用 → redis
// store 全局精确计数（多实例共享，键前缀分端口隔离）；未启用 → 内存 store
// 单实例计数（clone 开箱零依赖形态）。store 形态挂载期固化（Redis 连接为
// 启动期固化语义）；构造形态对照 openapiport/middleware.go 先例。
// 两级件均带 WithRateLimitFailOpen：store 运行期故障放行 + Warn（限流是
// 软保护，不连坐登录可用性）。
// enabled 每请求读 global.Config()（热更关停即直通）；限额为挂载期定值
// （ulule limiter 的 rate 随实例构造，改动需重启）。
func LoginRateLimit(port string) []gin.HandlerFunc {
	client, err := global.Redis().Get(global.RedisDefault)
	if err != nil {
		slog.Warn("login rate limiter: redis unavailable, per-instance counting",
			"port", port, "err", err)
		return loginLimiters(port, nil)
	}
	return loginLimiters(port, client)
}

// loginLimiters 构造两级登录限流件（store 注入缝：client nil → 内存 store，
// 供测试注入 miniredis 客户端验证共享计数/端口隔离/故障放行）。
func loginLimiters(port string, client *goredis.Client) []gin.HandlerFunc {
	ipLimit, acctLimit := loginRateLimits(port)

	ipLimiter := newLoginLimiter(client, "login:limiter:"+port+":byIp", ipLimit)
	acctLimiter := newLoginLimiter(client, "login:limiter:"+port+":byAccount", acctLimit)

	return []gin.HandlerFunc{
		gateLoginRateLimit(port, middleware.DynamicRateLimit(func(c *gin.Context) string {
			return "ip:" + c.ClientIP()
		}, ipLimiter, middleware.WithRateLimitFailOpen())),
		gateLoginRateLimit(port, middleware.DynamicRateLimit(func(c *gin.Context) string {
			return "acct:" + c.ClientIP() + "|" + loginAccount(c)
		}, acctLimiter, middleware.WithRateLimitFailOpen())),
	}
}

// newLoginLimiter 构造 ulule 限流器：client 非 nil → redis store（前缀按
// 端口隔离）；nil → 内存 store。redis store 构造失败降级内存（防御分支）。
func newLoginLimiter(client *goredis.Client, prefix string, limit int64) *limiter.Limiter {
	rate := limiter.Rate{Period: time.Minute, Limit: limit}

	if client != nil {
		store, err := limitredis.NewStoreWithOptions(client, limiter.StoreOptions{Prefix: prefix})
		if err == nil {
			return limiter.New(store, rate)
		}
		// 构造失败降级内存（防御分支）——留痕
		slog.Warn("login rate limiter: redis store construct failed, fallback to memory",
			"prefix", prefix, "err", err)
	}

	return limiter.New(
		memory.NewStoreWithOptions(limiter.StoreOptions{
			Prefix:          prefix,
			CleanUpInterval: limiter.DefaultCleanUpInterval,
		}),
		rate,
	)
}

// gateLoginRateLimit enabled 配置门（每请求读端口段，热更生效）：关闭时
// c.Next() 续走链上后续 handler——被包裹的限流件不在 handler 链上，跳过
// 即完全旁路本层限流；开启时交由限流件裁决（超限内部 Abort）。
func gateLoginRateLimit(port string, limit gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !loginRateLimitEnabled(port) {
			c.Next()
			return
		}
		limit(c)
	}
}

// loginRateLimits 挂载期读端口段限额（未配置（0）取集中缺省：IP 10/min、
// 账号 5/min）。
func loginRateLimits(port string) (ipPerMinute, accountPerMinute int64) {
	cnf := global.Config()
	section := &cnf.Server.User.RateLimit
	if port == "admin" {
		section = &cnf.Server.Admin.RateLimit
	}

	return section.IPPerMinuteOrDefault(), section.AccountPerMinuteOrDefault()
}

// loginRateLimitEnabled 每请求读端口段 enabled：nil=默认开（安全默认，
// 显式 false 才关闭）。
func loginRateLimitEnabled(port string) bool {
	cnf := global.Config()
	section := &cnf.Server.User.RateLimit
	if port == "admin" {
		section = &cnf.Server.Admin.RateLimit
	}

	if section.Enabled == nil {
		return true
	}
	return *section.Enabled
}

// loginAccount 预读 JSON body 提取账号（键2 的账号分量）。读完立即回填
// body（GetRawData 会抽干请求流，handler 的 ShouldBindJSON 不受预读影响）；
// 无账号字段/读取或解析失败回退空串——键2 退化为纯 IP 键。
// 预读包 1MB 上限（MaxBytesReader）：超长 body 不全量入内存，超限读取
// 报错走上述回退路径（空账号键 + handler 侧对残缺 body 绑定自然报错）。
func loginAccount(c *gin.Context) string {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, loginRateMaxBodyBytes)

	b, err := c.GetRawData()
	// 读取失败也回填已读字节：handler 侧行为与未预读时一致（残缺 body 由
	// handler 的绑定校验兜底报错）
	c.Request.Body = io.NopCloser(bytes.NewReader(b))
	if err != nil {
		return ""
	}

	var in struct {
		Account string `json:"account"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return ""
	}
	return in.Account
}

// IPOnlyRateLimit 仅 IP 级一级限流（无账号语义的公开端点挂载——OIDC 回调
// 等无 body 账号可提取的认证入口）：复用登录限流同款机制（newLoginLimiter
// store 双形态 + DynamicRateLimit + WithRateLimitFailOpen 软保护），enabled
// 门控照 gateLoginRateLimit 每请求读（热更关停即直通）；限额取
// ip_per_minute（未配置（0）取默认）。计数键空间独立（byIpOnly 前缀），与
// 登录两级限流互不掺水；不碰既有 LoginRateLimit。
func IPOnlyRateLimit(port string) gin.HandlerFunc {
	ipLimit, _ := loginRateLimits(port)

	client, err := global.Redis().Get(global.RedisDefault)
	if err != nil {
		slog.Warn("ip-only rate limiter: redis unavailable, per-instance counting",
			"port", port, "err", err)
		client = nil
	}
	ipLimiter := newLoginLimiter(client, "login:limiter:"+port+":byIpOnly", ipLimit)

	return gateLoginRateLimit(port, middleware.DynamicRateLimit(func(c *gin.Context) string {
		return "ip:" + c.ClientIP()
	}, ipLimiter, middleware.WithRateLimitFailOpen()))
}
