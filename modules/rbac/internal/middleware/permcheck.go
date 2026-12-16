// Package middleware rbac 模块中间件（单领域件；面级件归端口装配，此处不设）。
package middleware

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/httpcontext"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/internal/config"
	"server-api/internal/registry"
	"server-api/modules/rbac/internal/core"
	"server-api/shared/facepath"
)

// PermCheck 管理端权限校验件（经 registry.RegisterAdminRoleCheck 注入，
// 替换 account 守卫链的角色段
//   - 无授权用户：fail-secure 拒 403（401 裁决归 JWT 段；本件对齐 WithRole
//     先例的拒绝语义，不重复 401）
//   - 本人自助路由（内置 profile + 平台登记位）：已登录即放行，不落权限判定
//     （见 isSelfServiceRoute）
//   - super 角色（title="super"）短路放行（含未登记路由）
//   - 其余用户：权限集（PermSetOf——Cache 未启用降级直查）匹配请求
//     method+实际 path（URL.Path；权限点的 :param 段为通配声明、/* 尾缀
//     为前缀授权）
//   - 查询错误：fail-secure 拒 403（授权链不 500）
//   - 未命中且 strict（默认开）：拒 403；strict=false：放行+告警（显式
//     fail-open 语义）
func PermCheck() gin.HandlerFunc {
	return func(c *gin.Context) {
		htx, err := httpcontext.Parse(c)
		if err != nil || htx == nil || htx.User() == nil || htx.User().GetID() == 0 {
			permAbort(c, "no authorized user")
			return
		}
		userID := htx.User().GetID()
		ctx := c.Request.Context()

		// 本人自助路由（profile/登出/改密）：已登录用户对自身账号的操作不落
		// 角色权限判定，零权限用户亦须可达
		if isSelfServiceRoute(c) {
			c.Next()
			return
		}

		// super 短路（种子角色，全权语义；角色集缓存）
		roles, err := core.RolesOfUserCached(ctx, userID)
		if err != nil {
			permAbort(c, "load roles failed: "+err.Error())
			return
		}
		for _, r := range roles {
			if r.Title == core.RoleSuper {
				c.Next()
				return
			}
		}

		perms, err := core.PermSetOf(ctx, userID)
		if err != nil {
			permAbort(c, "load permissions failed: "+err.Error())
			return
		}

		if core.MatchPermission(perms, c.Request.Method, c.Request.URL.Path) {
			c.Next()
			return
		}

		if strictMode() {
			permAbort(c, "permission denied")
			return
		}
		slog.WarnContext(ctx, "rbac: route not covered by any permission (strict=false, allow)",
			"method", c.Request.Method, "path", c.Request.URL.Path, "user_id", userID)
		c.Next()
	}
}

// permAbort 统一 403 拒绝形态（对齐 pkg middleware.WithRole 先例）。
func permAbort(c *gin.Context, reason string) {
	slog.WarnContext(c.Request.Context(), "rbac: permission check rejected",
		"method", c.Request.Method, "path", c.Request.URL.Path, "reason", reason)
	_ = c.AbortWithError(http.StatusForbidden, xerror.NewXCode(xcode.Forbidden, "permission denied"))
}

// isSelfServiceRoute 本人自助路由判定：请求是否落在已登录用户对自身账号
// 操作的路由上——内置 GET {rbac 前缀}/profile ∪ 平台登记位的管理端登记
// （登出、改密等，宿主模块挂载期经 registry.RegisterSelfServiceRoute 登记）。
//
// 放行键 = method + 完整路由模板（c.FullPath：:param 段保持模板形态，与登记处
// 同一表达式）精确相等：更长模板（/tokens/refresh 对 /tokens）、尾斜杠、同模板
// 异 method 均不命中，仍落权限判定；未匹配路由 FullPath 为空恒不命中（不按
// URL 路径比对——比对的是路由模板，不是请求路径）。
//
// 登记表在请求期读取，不得在 PermCheck 构造期快照：宿主模块的登记可能晚于
// 本件构造（挂载序不定）。前缀同理按请求期配置求值（端口隔离模式）。
func isSelfServiceRoute(c *gin.Context) bool {
	fullPath := c.FullPath()
	if fullPath == "" {
		return false
	}
	method := c.Request.Method
	if method == http.MethodGet && fullPath == facepath.Prefix("admin", "rbac")+core.RouteProfile {
		return true
	}
	for _, r := range registry.SelfServiceRoutes(registry.PortAdmin) {
		if method == r.Method && fullPath == r.Path {
			return true
		}
	}
	return false
}

// strictMode strict 配置读取（[modules.rbac] strict，默认 true=fail-secure；
// 仅接受显式 false 为放行语义——类型异常按缺省 true 论）。
func strictMode() bool {
	m, ok := config.Current().Modules["rbac"]
	if !ok {
		return true
	}
	v, ok := m.Extras["strict"].(bool)
	if !ok {
		if raw, exists := m.Extras["strict"]; exists {
			slog.Warn("rbac: strict 配置类型异常（仅接受 bool），按 fail-secure 默认 true 处理", "value", raw)
		}
		return true
	}
	return v
}

// HasPermission 权限判定（跨模块只读出口与 facade 共用）：super 短路+
// 权限集匹配。不含 strict 未登记语义（查询语义恒为「命中与否」）。
func HasPermission(ctx context.Context, userID uint, method, path string) (bool, error) {
	roles, err := core.RolesOfUserCached(ctx, userID)
	if err != nil {
		return false, err
	}
	for _, r := range roles {
		if r.Title == core.RoleSuper {
			return true, nil
		}
	}
	perms, err := core.PermSetOf(ctx, userID)
	if err != nil {
		return false, err
	}
	return core.MatchPermission(perms, method, path), nil
}
