// HTTP 响应缓存件装配：分两条通道——受保护路由挂鉴权守卫链尾（鉴权通过后按
// 规则与上下文用户缓存）；公开路由由引擎级匿名件处理（无用户维度）。
// 本包不得 import helper：守卫组合点位于 helper 包，需引用本包构造缓存件。
package middleware

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"
	"github.com/redis/go-redis/v9"

	"server-api/internal/config"
	"server-api/internal/global"
)

var (
	httpCacheClients sync.Map // 端口名 → *redis.Client
	publicRuleWarned sync.Map // "端口 路由模板" → true（公开规则误指受保护路由，进程内按路由只告警一次）
)

// HTTPCacheForGuard 构造受保护路由 HTTP 缓存件（挂鉴权守卫链尾）。
// 未启用或无受保护规则时返回 (nil, false)。
// 返回的件只对「GET 且命中受保护规则且 userIDFunc 返回非 0」的请求调用缓存，
// 其余直接 c.Next() 放行。
func HTTPCacheForGuard(
	port string,
	cnf config.HTTPCacheConfig,
	userIDFunc func(*gin.Context) (uint, error),
) (gin.HandlerFunc, bool) {
	if !cnf.Enabled {
		return nil, false
	}
	rules := rulesForScope(cnf, false)
	if len(rules) == 0 {
		return nil, false
	}

	inner := newHTTPCache(port, cnf, userIDFunc, rules, "")
	return func(c *gin.Context) {
		if c.Request.Method != http.MethodGet {
			c.Next()
			return
		}
		if _, matched := matchRouteRule(rules, c.FullPath()); !matched {
			c.Next()
			return
		}
		if userIDFunc == nil {
			c.Next()
			return
		}
		uid, err := userIDFunc(c)
		if err != nil || uid == 0 {
			c.Next()
			return
		}
		inner(c)
	}, true
}

// HTTP 缓存键的应用维度头：开放面链尾件把已验签的应用写回该请求头，
// 经依赖包的全局头键计入缓存键。
const openAPIAppIDHeader = "App-Id"

// HTTPCacheForOpenAPI 构造开放面 HTTP 缓存件（挂开放面鉴权链尾）。
// 未启用或无受保护规则时返回 (nil, false)。
// 恒按应用维度分键：应用取 appID 返回的上下文身份（验签已通过），链尾件把它
// 写回 App-Id 请求头后交给依赖包缓存件——请求自带的 App-Id 头被覆盖，
// 冒用他应用 App-Id 读不到别家应用的缓存。非 GET、规则未命中或 appID 返回
// false（无已验签应用）的请求直接 c.Next() 放行。
func HTTPCacheForOpenAPI(
	cnf config.HTTPCacheConfig,
	appID func(*gin.Context) (string, bool),
) (gin.HandlerFunc, bool) {
	if !cnf.Enabled {
		return nil, false
	}
	rules := rulesForScope(cnf, false)
	if len(rules) == 0 {
		return nil, false
	}

	inner := newHTTPCache("openapi", cnf, nil, withoutUserDimension(rules), openAPIAppIDHeader)
	return func(c *gin.Context) {
		if c.Request.Method != http.MethodGet {
			c.Next()
			return
		}
		if _, matched := matchRouteRule(rules, c.FullPath()); !matched {
			c.Next()
			return
		}
		if appID == nil {
			c.Next()
			return
		}
		id, ok := appID(c)
		if !ok || id == "" {
			c.Next()
			return
		}
		c.Request.Header.Set(openAPIAppIDHeader, id)
		inner(c)
	}, true
}

// HTTPCacheForPublic 构造公开路由 HTTP 缓存件（引擎级匿名件，经端口装配挂载）。
// 未启用或无公开规则时返回 (nil, false)。
// 非 GET 直接放行；处理链含受保护标记环的路由不存不取——命中公开规则时按
// 路由告警一次并放行；其余请求交依赖包缓存件处理，缓存键不含用户维度。
func HTTPCacheForPublic(port string, cnf config.HTTPCacheConfig) (gin.HandlerFunc, bool) {
	if !cnf.Enabled {
		return nil, false
	}
	rules := rulesForScope(cnf, true)
	if len(rules) == 0 {
		return nil, false
	}

	inner := newHTTPCache(port, cnf, nil, withoutUserDimension(rules), "")
	return func(c *gin.Context) {
		if c.Request.Method != http.MethodGet {
			c.Next()
			return
		}
		if RouteGuarded(c) {
			if rule, matched := matchRouteRule(rules, c.FullPath()); matched {
				if _, loaded := publicRuleWarned.LoadOrStore(port+" "+c.FullPath(), true); !loaded {
					slog.WarnContext(c.Request.Context(),
						"http cache: public rule matches a protected route, rule has no effect",
						"port", port,
						"rule", rule.Path,
						"route", c.FullPath(),
					)
				}
			}
			c.Next()
			return
		}
		inner(c)
	}, true
}

// withoutUserDimension 返回规则副本，每条规则的 ByUser 置为指向 false 的新指针（不改原切片）。
func withoutUserDimension(rules []config.HTTPCacheRule) []config.HTTPCacheRule {
	out := make([]config.HTTPCacheRule, len(rules))
	for i, r := range rules {
		disabled := false
		r.ByUser = &disabled
		out[i] = r
	}
	return out
}

// CloseHTTPCache 关闭并清空各端口的 HTTP 缓存 Redis 客户端，供停机释放调用
// （客户端按端口惰性建连、进程内复用，不随请求结束关闭）。可重复调用；
// 某个客户端关闭出错不中断其余客户端，错误汇总返回。
func CloseHTTPCache() error {
	var errs []error
	httpCacheClients.Range(func(k, v any) bool {
		if c, ok := v.(*redis.Client); ok {
			if err := c.Close(); err != nil {
				errs = append(errs, fmt.Errorf("close http cache client %v: %w", k, err))
			}
		}
		httpCacheClients.Delete(k)
		return true
	})
	return errors.Join(errs...)
}

// ResetHTTPCacheForTest 测试专用：在 CloseHTTPCache 之上再清空误配告警记录（生产禁用）。
func ResetHTTPCacheForTest() {
	_ = CloseHTTPCache()
	publicRuleWarned.Range(func(k, _ any) bool {
		publicRuleWarned.Delete(k)
		return true
	})
}

// HTTPCacheClientCountForTest 测试专用：返回当前登记的缓存 Redis 客户端数量，
// 供停机释放用例核对登记表已清空（生产禁用）。
func HTTPCacheClientCountForTest() int {
	n := 0
	httpCacheClients.Range(func(_, _ any) bool {
		n++
		return true
	})
	return n
}

// matchRouteRule 按路由模板（gin FullPath）匹配规则：精确或 path+"/" 前缀命中，
// 多条命中取后配置者。
func matchRouteRule(rules []config.HTTPCacheRule, fullPath string) (config.HTTPCacheRule, bool) {
	if fullPath == "" {
		return config.HTTPCacheRule{}, false
	}
	var (
		matched config.HTTPCacheRule
		ok      bool
	)
	for _, r := range rules {
		if r.Path == "" {
			continue
		}
		if fullPath == r.Path || strings.HasPrefix(fullPath, r.Path+"/") {
			matched = r
			ok = true
		}
	}
	return matched, ok
}

// rulesForScope 按作用域过滤规则并保持原序（public=true 取公开规则，false 取受保护规则）。
func rulesForScope(cnf config.HTTPCacheConfig, public bool) []config.HTTPCacheRule {
	var out []config.HTTPCacheRule
	for _, r := range cnf.Rules {
		if r.IsPublic() == public {
			out = append(out, r)
		}
	}
	return out
}

// httpCacheClient 返回指定端口的缓存 Redis 客户端（每端口一个，sync.Map 定型）。
func httpCacheClient(port string, cnf config.HTTPCacheConfig) *redis.Client {
	if v, ok := httpCacheClients.Load(port); ok {
		return v.(*redis.Client)
	}
	client := redis.NewClient(&redis.Options{
		Addr:     cnf.Addr,
		Password: cnf.Password,
		DB:       cnf.DB,
	})
	actual, loaded := httpCacheClients.LoadOrStore(port, client)
	if loaded {
		_ = client.Close()
		return actual.(*redis.Client)
	}
	return client
}

// newHTTPCache 按端口配置与规则切片组装依赖包 HTTP 缓存中间件。
// 依赖包选项类型位于内部包无法具名：先由 optionList 推断出切片类型，
// 再在非泛型函数体内按需 append 具体选项。
// headerKey 非空时登记为全局缓存键头：该请求头的值计入缓存键。
func newHTTPCache(
	port string,
	cnf config.HTTPCacheConfig,
	userIDFunc func(*gin.Context) (uint, error),
	rules []config.HTTPCacheRule,
	headerKey string,
) gin.HandlerFunc {
	opts := optionList(
		middleware.WithHttpCacheRedisStore(httpCacheClient(port, cnf)),
		middleware.WithHttpCacheLogger(global.Log),
		middleware.WithHttpCacheDebug(!global.Env().IsProd()),
		middleware.WithHttpCacheKeyPrefix(port),
		middleware.WithHttpCacheGlobalSkipFields("v"),
	)
	if headerKey != "" {
		opts = append(opts, middleware.WithHttpCacheGlobalHeaderKey(headerKey))
	}
	// 段级缺省时长显式传入（未配置（0）取集中缺省 5 分钟）；规则级未写
	// ttl 时回落到它
	sectionDefault := cnf.DefaultTTLOrDefault()
	opts = append(opts, middleware.WithHttpCacheGlobalDuration(sectionDefault))
	if userIDFunc != nil {
		opts = append(opts, middleware.WithHttpCacheUserIDFunc(userIDFunc))
	}
	for _, r := range rules {
		opts = append(opts, middleware.WithHttpCacheRouteSkipFiledRule(
			r.Path,
			r.ByUserEnabled(),
			r.TTLOrDefault(sectionDefault),
			r.SkipQuery...,
		))
	}
	return middleware.HttpCache(opts...)
}

// optionList 经类型参数推断创建无法具名的选项切片。
func optionList[O any](first O, rest ...O) []O {
	return append([]O{first}, rest...)
}
