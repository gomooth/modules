package helper

import (
	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/jwt"
	"github.com/gomooth/pkg/http/jwt/jwtstore"
	"github.com/gomooth/pkg/http/middleware"

	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/account/internal/attr"
	sharedaudit "server-api/shared/audit"
)

// AdminGuard 管理端口受保护组中间件链（面壳组与 auth 域受保护组共用同一组合，前缀经 facepath）；
// 改端口安全策略只动这里。形态经 SessionMode 切换（helper/jwt_option.go）：
// stateless（默认）= 无状态 access+refresh 双轨（access 30 分钟短寿命，401 后
// 凭 refresh token 调刷新端点换新）；stateful = 有状态滑动过期（Check 顺延空闲窗口）。
// 角色段经 registry 注入位反转：未注入=出厂 WithRole 枚举校验；授权模块（如 RBAC）
// Register 相位注入即替换该段，卸载自动回退（注入位契约见 internal/registry RegisterAdminRoleCheck）。
// 链尾 identity setter 为审计中间件写入操作者身份（sharedaudit.IdentityKey——模块→模块
// 的解耦键，平台侧不 import 模块）。
func AdminGuard() []gin.HandlerFunc {
	if SessionMode() == SessionModeStateful {
		return statefulAdminGuard()
	}

	chain := []gin.HandlerFunc{
		middleware.RESTFul(global.ApiVersionLatest),
		middleware.JWTWith(
			[]byte(global.Config().App.Secret),
			attr.NewRole,
		),
	}
	chain = appendRoleSegment(chain)
	return append(chain, auditIdentitySetter())
}

func statefulAdminGuard() []gin.HandlerFunc {
	chain := []gin.HandlerFunc{
		middleware.RESTFul(global.ApiVersionLatest),
		middleware.JWTStatefulWith(
			[]byte(global.Config().App.Secret),
			attr.NewRole,
			jwtstore.NewMultiRedisStore(global.AdminSessionStoreClient), // 多地登录
			jwt.WithIdleTTL(SessionIdleTTL),                             // 滑动过期：Check 命中顺延空闲窗口
		),
	}
	chain = appendRoleSegment(chain)
	return append(chain, auditIdentitySetter())
}

func appendRoleSegment(chain []gin.HandlerFunc) []gin.HandlerFunc {
	if factory, injected := registry.AdminRoleCheck(); injected {
		return append(chain, factory())
	}
	return append(chain, middleware.WithRole(attr.RoleSuper))
}

// UserGuard 用户端口受保护组中间件链（链同构：单端登录 + RoleUser；
// auth 域受保护组与未来用户端业务域共用）。形态切换同 AdminGuard。
func UserGuard() []gin.HandlerFunc {
	if SessionMode() == SessionModeStateful {
		return statefulUserGuard()
	}

	return []gin.HandlerFunc{
		middleware.RESTFul(global.ApiVersionLatest),
		middleware.JWTWith(
			[]byte(global.Config().App.Secret),
			attr.NewRole,
		),
		middleware.WithRole(attr.RoleUser),
		auditIdentitySetter(),
	}
}

func statefulUserGuard() []gin.HandlerFunc {
	return []gin.HandlerFunc{
		middleware.RESTFul(global.ApiVersionLatest),
		middleware.JWTStatefulWith(
			[]byte(global.Config().App.Secret),
			attr.NewRole,
			jwtstore.NewSingleRedisStore(global.SessionStoreClient), // 单端登录
			jwt.WithIdleTTL(SessionIdleTTL),                         // 滑动过期：Check 命中顺延空闲窗口
		),
		middleware.WithRole(attr.RoleUser),
		auditIdentitySetter(),
	}
}

// auditIdentitySetter guard 链尾身份注入：复析 JWT（调用形态对照
// internal/middleware/http_cache.go 的 ParseJWTUser）成功 → 写 sharedaudit.IdentityKey；
// 失败不写（JWT 中间件已 abort 401，setter 不会执行；防御性兜底不 set）。
// 审计中间件在后置采集阶段读取该键取操作者身份。Role 取最强角色（genre
// 最大）：管理员常持 roles=[user,super]，取首个会把管理操作记成 user。
func auditIdentitySetter() gin.HandlerFunc {
	jwtOpt := JWTOption()
	return func(c *gin.Context) {
		user, err := jwt.ParseJWTUser(c, jwtOpt)
		if err != nil || user == nil {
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
	}
}
