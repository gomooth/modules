package roles

import (
	"github.com/gin-gonic/gin"
)

// Register Roles管理路由分组（域包导出；由 gen-api 自动挂载进面壳 main.go——
// import + 调用，幂等）。openapi 面新域须自行挂 mw.Auth()（docs/gen-api.md 挂载说明）。
func Register(router gin.IRouter) {
	api := Controller{}
	ra := router.Group("/roles")
	{
		ra.GET("", api.Paginate)
		ra.POST("", api.Create)
		ra.GET("/:id", api.Detail)
		ra.PUT("/:id", api.Modify)
		ra.DELETE("/:id", api.Delete)

		// 角色-权限全量替换（嵌套资源：角色名下的权限集）
		ra.GET("/:id/permissions", api.Permissions)
		ra.PUT("/:id/permissions", api.ReplacePermissions)

		// 用户-角色绑定（管理面紧凑单域承载；用户资源以 id 直挂）
		ra.GET("/users/:userID", api.UserRoles)
		ra.PUT("/users/:userID", api.ReplaceUserRoles)

		// 当前登录者 profile（前端路由判定数据源）
		router.GET("/profile", api.Profile)
	}
}
