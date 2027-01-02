// Package adminapi audit 模块管理端面（薄：controller 与路由挂载）。
// 只准 import internal/service/admin（+ core 只读）；请求/响应 DTO 与格式校验在本包。
// 面壳内登记下载端点的内容协商豁免（与路由挂载同相位——facepath.Prefix 依赖
// 配置解析后的隔离模式）。
package adminapi

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"server-api/internal/registry"
	"server-api/modules/account"
	auditdom "server-api/modules/audit/adminapi/audit"
	domainauditdom "server-api/modules/audit/adminapi/domainaudit"
	"server-api/shared/facepath"
)

// Register 挂载 audit 模块管理端路由（由端口运行器调用）。
func Register(router *gin.Engine) {
	prefix := facepath.Prefix("admin", "audit")

	// 模块存活探针（公开；前缀经 facepath——端口隔离模式运行时决定）
	router.GET(prefix+"/ping", func(c *gin.Context) {
		c.JSON(200, gin.H{"module": "audit", "face": "adminapi"})
	})

	// 公开组（同模块命名空间、无 guard——真无鉴权端点收组；gen-api --public 域挂这里）
	public := router.Group(prefix)
	// 受保护组（面壳建现成组，业务域收组不自建；认证域例外：公开+受保护两组域内自建）
	protected := router.Group(prefix, account.Facade.AdminGuard()...)
	_ = public

	// 领域审计流式导出端点的内容协商豁免（Accept 非 JSON 媒体类型——浏览器
	// 直连下载；登记面壳挂载相位，与 protected 组路由同一前缀求值）
	registry.RegisterRESTFulIgnore(registry.PortAdmin, http.MethodGet, prefix+"/domain-audits/export")

	// NOTE: 域 Register 在此组合（受保护域收 protected；公开域收 public；认证域域内自建）

	auditdom.Register(protected)
	domainauditdom.Register(protected)
}
