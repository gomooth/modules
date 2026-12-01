package user

import (
	"github.com/gin-gonic/gin"
)

// Register 管理端用户域路由分组（收面壳传入的受保护组；
// spec 见 .ai-docs/superpowers/specs/2026-11-28-face-router-cohesion-design.md）。
func Register(router gin.IRouter) {
	api := Controller{}

	ra := router.Group("/users")
	{
		ra.GET("", api.Paginate)
		ra.POST("", api.Create)
		ra.PUT("/:id", api.Modify)
	}
}
