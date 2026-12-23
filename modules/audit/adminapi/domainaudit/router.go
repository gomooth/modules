// Package domainaudit audit 模块管理端领域审计域（薄：路由分组挂载）。
package domainaudit

import "github.com/gin-gonic/gin"

// Register 挂载领域审计域路由（收面壳受保护组——组前缀经 facepath，guard
// 由面壳组合；本域不自建安全组合）。export 为流式下载端点，内容协商豁免由
// 面壳 main.go 经 registry.RegisterRESTFulIgnore 登记（与路由挂载同相位）。
func Register(r gin.IRouter) {
	ctrl := new(Controller)

	r.GET("/domain-audits", ctrl.List)
	r.GET("/domain-audits/facets", ctrl.Facets)
	r.GET("/domain-audits/export", ctrl.Export)
}
