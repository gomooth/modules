package permissions

import (
	"github.com/gin-gonic/gin"
)

// Register Permissions管理路由分组（域包导出；由 gen-api 自动挂载进面壳 main.go——
// import + 调用，幂等）。openapi 面新域须自行挂 mw.Auth()（docs/gen-api.md 挂载说明）。
func Register(router gin.IRouter) {
	api := Controller{}
	ra := router.Group("/permissions")
	{
		ra.GET("", api.Paginate)

		ra.POST("/sync", api.Sync)

		ra.GET("/:id", api.Detail)

		ra.PUT("/:id", api.Modify)

	}
}
