package departments

import (
	"github.com/gin-gonic/gin"
)

// Register 部门域路由（由面壳 NOTE 锚组合挂载）。
func Register(router gin.IRouter) {
	api := Controller{}
	da := router.Group("/departments")
	{
		da.GET("", api.Tree)
		da.POST("", api.Create)
		da.GET("/:id", api.Detail)
		da.PUT("/:id", api.Modify)
		da.DELETE("/:id", api.Delete)

		// 用户-部门绑定（用户资源以 id 直挂——与角色绑定端点形态对称）
		da.GET("/users/:userID", api.UserDepartments)
		da.PUT("/users/:userID", api.ReplaceUserDepartments)
	}
	// 角色 scope 设置挂角色资源（前缀经域内独立注册）
	router.PUT("/roles/:id/scope", api.SetRoleScope)
}
