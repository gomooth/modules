package roles

import (
	"github.com/gin-gonic/gin"

	"server-api/modules/rbac/internal/core"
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

		// 角色授权（菜单绑定 + 权限点绑定合并读写：角色名下的嵌套资源）
		ra.GET("/:id/authorization", api.Authorization)
		ra.PUT("/:id/authorization", api.ReplaceAuthorization)

		// 用户-角色绑定（管理面紧凑单域承载；用户资源以 id 直挂；
		// 批量查询为静态段路由，gin 静态段优先于 :userID 参数段）
		ra.GET("/users", api.BatchUserRoles)
		ra.GET("/users/:userID", api.UserRoles)
		ra.PUT("/users/:userID", api.ReplaceUserRoles)

		// 用户-权限点直授（账号直授权限：与角色授权取并集；同一管理边界）
		ra.GET("/users/:userID/permissions", api.UserPermissions)
		ra.PUT("/users/:userID/permissions", api.ReplaceUserPermissions)

		// 当前登录者 profile（前端路由判定数据源；守卫按同一常量放行本人自助访问）
		router.GET(core.RouteProfile, api.Profile)
	}
}
