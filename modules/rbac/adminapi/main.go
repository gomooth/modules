// Package adminapi rbac 模块管理端面（薄：controller 与路由挂载）。
// 只准 import internal/service/admin（+ core 只读）；请求/响应 DTO 与格式校验在本包。
package adminapi

import (
	"github.com/gin-gonic/gin"

	"server-api/modules/account"
	"server-api/modules/rbac/adminapi/departments"
	"server-api/modules/rbac/adminapi/menus"
	"server-api/modules/rbac/adminapi/permissions"
	"server-api/modules/rbac/adminapi/roles"
	"server-api/shared/facepath"
)

// Register 挂载 rbac 模块管理端路由（由端口运行器调用）。
func Register(router *gin.Engine) {
	// 模块存活探针（公开；前缀经 facepath——端口隔离模式运行时决定）
	router.GET(facepath.Prefix("admin", "rbac")+"/ping", func(c *gin.Context) {
		c.JSON(200, gin.H{"module": "rbac", "face": "adminapi"})
	})

	// 公开组（同模块命名空间、无 guard——真无鉴权端点收组；gen-api --public 域挂这里）
	public := router.Group(facepath.Prefix("admin", "rbac"))
	// 受保护组（面壳建现成组，业务域收组不自建；认证域例外：公开+受保护两组域内自建）
	protected := router.Group(facepath.Prefix("admin", "rbac"), account.Facade.AdminGuard()...)
	// 空组占位引用（首个 gen-api 挂载前 public/protected 未被使用会编译红；挂载后冗余但合法，可删）
	_ = public

	// NOTE: 域 Register 在此组合（受保护域收 protected；公开域收 public；认证域域内自建）
	// product.Register(protected)

	permissions.Register(protected)

	roles.Register(protected)

	menus.Register(protected)

	departments.Register(protected)

}
