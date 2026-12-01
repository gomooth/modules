package menus

import (
	"github.com/gin-gonic/gin"
)

// Register 菜单域路由（由面壳 NOTE 锚组合挂载）。
func Register(router gin.IRouter) {
	api := Controller{}
	ma := router.Group("/menus")
	{
		ma.GET("", api.Tree)
		ma.POST("", api.Create)
		ma.GET("/:id", api.Detail)
		ma.PUT("/:id", api.Modify)
		ma.DELETE("/:id", api.Delete)

		// 角色-菜单绑定（嵌套资源）
		ma.GET("/:id/role-menus", api.RoleMenus)
		ma.PUT("/:id/role-menus", api.ReplaceRoleMenus)
	}
}
