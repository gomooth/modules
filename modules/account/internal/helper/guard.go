package helper

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/jwt"
	"github.com/gomooth/pkg/http/jwt/jwtstore"
	"github.com/gomooth/pkg/http/middleware"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/account/internal/attr"
	accountmw "server-api/modules/account/internal/middleware"
	sharedaudit "server-api/shared/audit"
)

// restfulNegotiator 出厂 RESTFul 内容协商件（包级一次构造，非每请求新建）：
// RestfulGuard 未命中登记豁免时委托它。
var restfulNegotiator = middleware.RESTFul(global.ApiVersionLatest)

// RestfulGuard RESTFul 内容协商守卫段：请求期读 registry 的内容协商豁免表
// （业务模块面壳挂载相位（adminapi/main.go，配置解析后）经 RegisterRESTFulIgnore 登记——流式/下载/浏览器
// 直连端点 Accept 非 JSON 媒体类型，平台模块无从得知这类路由），命中即放行；
// 未命中委托出厂件（restfulNegotiator）。读取须在请求期——登记可能晚于守卫
// 构造（宿主模块挂载序不定），构造期快照会漏（契约同 RegisterSelfServiceRoute）。
func RestfulGuard(port registry.Port) gin.HandlerFunc {
	return func(c *gin.Context) {
		for _, ig := range registry.RESTFulIgnores(port) {
			if ig.Path == c.FullPath() && strings.EqualFold(ig.Method, c.Request.Method) {
				c.Next()
				return
			}
		}
		restfulNegotiator(c)
	}
}

// AdminGuard 管理端口受保护组中间件链（面壳组与 auth 域受保护组共用同一组合，前缀经 facepath）；
// 改端口安全策略只动这里。链形：受保护标记 → RESTFul（RestfulGuard，请求期读
// registry 内容协商豁免表）→ JWT → 面绑定 → 角色段 →
// 审计身份注入 → HTTP 缓存（[server.admin.cache] 启用且含受保护规则时才挂）。
// 首环标记供引擎级的匿名缓存件识别受保护路由；形态经 SessionMode 切换（helper/jwt_option.go）：
// stateless（默认）= 无状态 access+refresh 双轨（access 寿命经 [app].access_token_ttl
// 可配、缺省 30 分钟，401 后凭 refresh token 调刷新端点换新）；stateful = 有状态
// 滑动过期（Check 顺延空闲窗口）。无状态链在面绑定后插短期封禁段（仅 stateless——
// access 签发后不可吊销，禁用/删除/降权经封禁标记即时失效；有状态链由 store
// 清理直接踢下线，无需标记）。
// 角色段经 registry 注入位反转：未登记=出厂 WithRole 枚举校验；授权模块（如 RBAC）
// Register 相位登记的角色校验件按注册序全部挂载、任一拒绝即止（登记非空时出厂默认
// 不叠加；注入位契约见 internal/registry RegisterAdminRoleCheck）。
// 身份注入为审计中间件写入操作者身份（sharedaudit.IdentityKey——模块→模块
// 的解耦键，平台侧不 import 模块），并把同一操作者以 sharedaudit.Actor 注入请求
// ctx；链尾缓存件在鉴权与身份注入之后：
// 未登录/无权限请求到不了缓存，命中回放时审计身份已就绪。
func AdminGuard() []gin.HandlerFunc {
	if SessionMode() == SessionModeStateful {
		return statefulAdminGuard()
	}

	chain := []gin.HandlerFunc{
		accountmw.ProtectedRouteMark,
		RestfulGuard(registry.PortAdmin),
		middleware.JWTWith(
			[]byte(global.Config().App.Secret),
			attr.NewRole,
		),
	}
	chain = append(chain, faceGuard("admin"))
	chain = append(chain, blockedUserGuard()) // 短期封禁段：禁用/删除/降权即时踢下线（仅 stateless）
	chain = appendRoleSegment(chain)
	chain = append(chain, auditIdentitySetter())
	return withHTTPCacheTail(chain, "admin", global.Config().Server.Admin.Cache)
}

func statefulAdminGuard() []gin.HandlerFunc {
	// stateful 会话链依赖会话客户端（挂载期固化，同 store 构造器）：会话
	// Redis 未装配不降级（ErrSessionRedisDisabled 同一契约——降级即登录态
	// 全失守），fail-fast 拒绝挂载、启动期直见因。
	adminClient, err := sessionAdminClient()
	if err != nil {
		panic(fmt.Sprintf("stateful admin guard requires session redis: %v", err))
	}
	chain := []gin.HandlerFunc{
		accountmw.ProtectedRouteMark,
		RestfulGuard(registry.PortAdmin),
		middleware.JWTStatefulWith(
			[]byte(global.Config().App.Secret),
			attr.NewRole,
			jwtstore.NewMultiRedisStore(adminClient), // 多地登录
			jwt.WithIdleTTL(SessionIdleTTL),          // 滑动过期：Check 命中顺延空闲窗口
		),
	}
	chain = append(chain, faceGuard("admin"))
	chain = appendRoleSegment(chain)
	chain = append(chain, auditIdentitySetter())
	return withHTTPCacheTail(chain, "admin", global.Config().Server.Admin.Cache)
}

func appendRoleSegment(chain []gin.HandlerFunc) []gin.HandlerFunc {
	factories := registry.AdminRoleChecks()
	if len(factories) == 0 {
		return append(chain, middleware.WithRole(attr.RoleSuper))
	}
	for _, factory := range factories {
		chain = append(chain, factory())
	}
	return chain
}

// UserGuard 用户端口受保护组中间件链（链同构：单端登录 + RoleUser；
// auth 域受保护组与未来用户端业务域共用）。链形：受保护标记 → RESTFul
// （RestfulGuard，请求期读 registry 内容协商豁免表）→ JWT →
// 面绑定 → RoleUser → 审计身份注入 → HTTP 缓存（[server.user.cache] 启用且含
// 受保护规则时才挂）。首环标记、形态切换与链尾缓存件语义同 AdminGuard。
func UserGuard() []gin.HandlerFunc {
	if SessionMode() == SessionModeStateful {
		return statefulUserGuard()
	}

	chain := []gin.HandlerFunc{
		accountmw.ProtectedRouteMark,
		RestfulGuard(registry.PortUser),
		middleware.JWTWith(
			[]byte(global.Config().App.Secret),
			attr.NewRole,
		),
		faceGuard("user"),
		middleware.WithRole(attr.RoleUser),
		auditIdentitySetter(),
	}
	return withHTTPCacheTail(chain, "user", global.Config().Server.User.Cache)
}

func statefulUserGuard() []gin.HandlerFunc {
	// 语义同 statefulAdminGuard：会话 Redis 未装配 fail-fast 拒绝挂载。
	userClient, err := sessionUserClient()
	if err != nil {
		panic(fmt.Sprintf("stateful user guard requires session redis: %v", err))
	}
	chain := []gin.HandlerFunc{
		accountmw.ProtectedRouteMark,
		RestfulGuard(registry.PortUser),
		middleware.JWTStatefulWith(
			[]byte(global.Config().App.Secret),
			attr.NewRole,
			jwtstore.NewSingleRedisStore(userClient), // 单端登录
			jwt.WithIdleTTL(SessionIdleTTL),          // 滑动过期：Check 命中顺延空闲窗口
		),
		faceGuard("user"),
		middleware.WithRole(attr.RoleUser),
		auditIdentitySetter(),
	}
	return withHTTPCacheTail(chain, "user", global.Config().Server.User.Cache)
}

// withHTTPCacheTail 按端口配置在守卫链尾追加 HTTP 缓存件（enabled 且含受保护规则才挂）。
func withHTTPCacheTail(chain []gin.HandlerFunc, port string, cnf config.HTTPCacheConfig) []gin.HandlerFunc {
	if cache, ok := accountmw.HTTPCacheForGuard(port, cnf, contextUserID); ok {
		return append(chain, cache)
	}
	return chain
}

// contextUserID 缓存键的用户分量：守卫已把用户写入上下文，零二次解析。
func contextUserID(c *gin.Context) (uint, error) { return UserFromContext(c).GetID(), nil }

// faceGuard 面绑定校验（guard 链内、JWT 解析之后零二次验签）：token 携带
// 签发面 face claim（issueToken 写入），与端口面不匹配即 401——Roles()
// 恒含 RoleUser 使角色段对跨面 access 天然放行（admin 端签发的 token 可过
// 用户端口 guard），面绑定是该越权面的唯一防线。面绑定引入前签发的存量
// token 无 face claim，同样拒绝（一次性失效，重登即得新形态）。
func faceGuard(face string) gin.HandlerFunc {
	return func(c *gin.Context) {
		user := UserFromContext(c)
		if user == nil || user.GetID() == 0 || user.Extend["face"] != face {
			_ = c.AbortWithError(http.StatusUnauthorized,
				xerror.NewXCode(xcode.Unauthorized, "token face mismatch"))
			return
		}
		c.Next()
	}
}

// auditIdentitySetter guard 链尾身份注入：复用 HttpContext 已解析用户
// （JWT 中间件写入——零二次验签；UserFromContext 失败返回零值 ID=0 即不写，
// 与复析失败同语义）。审计中间件在后置采集阶段读取该键取操作者身份。
// Role 取最强角色（genre 最大）：管理员常持 roles=[user,super]，取首个
// 会把管理操作记成 user。
// 同一操作者另以 sharedaudit.Actor 注入请求 ctx：HTTP 级采集读 gin context
// 键，业务 service 在请求内读 ctx（领域审计事件 Emit 的缺省操作者来源）。
func auditIdentitySetter() gin.HandlerFunc {
	return func(c *gin.Context) {
		user := UserFromContext(c)
		if user == nil || user.GetID() == 0 {
			return
		}
		role := ""
		var strongest uint8
		for _, r := range user.RolesRef() {
			if g := attr.Role2Genre(r); g >= strongest {
				strongest = g
				role = r.String()
			}
		}
		c.Set(sharedaudit.IdentityKey, sharedaudit.Identity{
			UserID:  user.ID,
			Account: user.Account,
			Role:    role,
		})
		c.Request = c.Request.WithContext(sharedaudit.WithActor(c.Request.Context(), sharedaudit.Actor{
			UserID:  user.ID,
			Account: user.Account,
			IP:      c.ClientIP(),
		}))
	}
}
