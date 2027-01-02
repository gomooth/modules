// Package adminapi system 模块管理端面（薄：controller 与路由挂载）。
// 只准 import internal/service/admin（+ core 只读）；请求/响应 DTO 与格式校验在本包。
package adminapi

import (
	"github.com/gin-gonic/gin"

	"server-api/modules/account"
	versionsdom "server-api/modules/system/adminapi/versions"
	"server-api/shared/facepath"
)

// Register 挂载 system 模块管理端路由（由端口运行器调用）。
func Register(router *gin.Engine) {
	// 模块存活探针（公开；前缀经 facepath——端口隔离模式运行时决定）
	router.GET(facepath.Prefix("admin", "system")+"/ping", func(c *gin.Context) {
		c.JSON(200, gin.H{"module": "system", "face": "adminapi"})
	})

	// 公开组（同模块命名空间、无 guard——真无鉴权端点收组；gen-api --public 域挂这里）
	public := router.Group(facepath.Prefix("admin", "system"))
	// 受保护组（面壳建现成组，业务域收组不自建；认证域例外：公开+受保护两组域内自建）
	protected := router.Group(facepath.Prefix("admin", "system"), account.Facade.AdminGuard()...)
	_ = public

	// NOTE: 域 Register 在此组合（受保护域收 protected；公开域收 public；认证域域内自建）

	versionsdom.Register(protected)
}
