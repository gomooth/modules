package helper

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/jwt"
	"github.com/gomooth/pkg/http/jwt/jwtstore"
	"github.com/gomooth/pkg/http/middleware"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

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
	chain = append(chain, faceGuard("admin"))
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
	chain = append(chain, faceGuard("admin"))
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
		faceGuard("user"),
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
		faceGuard("user"),
		middleware.WithRole(attr.RoleUser),
		auditIdentitySetter(),
	}
}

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
	}
}
