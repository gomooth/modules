// Package audit audit 模块管理端查询域（薄：路由分组挂载）。
package audit

import "github.com/gin-gonic/gin"

// Register 挂载审计查询域路由（收面壳受保护组——组前缀经 facepath，guard
// 由面壳组合；本域不自建安全组合）。
func Register(r gin.IRouter) {
	ctrl := new(Controller)

	r.GET("/audits", ctrl.List)
}
