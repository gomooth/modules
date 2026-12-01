package auth

import (
	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"

	"server-api/internal/global"
	"server-api/modules/account/internal/helper"
	accountmw "server-api/modules/account/internal/middleware"
	"server-api/shared/facepath"
)

// Register 用户端认证域路由分组（面壳 main.go NOTE 锚组合；
// spec 见 .ai-docs/superpowers/specs/2026-11-28-face-router-cohesion-design.md）。
func Register(router gin.IRouter) {
	api := Controller{}

	// 公开：登录（两级限流防爆破：IP 级 + IP+账号级；enabled 缺省=开）
	ra := router.Group(
		facepath.Prefix("user", "account")+"/auth",
		middleware.RESTFul(global.ApiVersionLatest),
	)
	ra.Use(accountmw.LoginRateLimit("user")...)
	{
		ra.POST("/tokens", api.Token)
	}

	// 认证：登出 + 改密（组合单点 helper.UserGuard）
	ra2 := router.Group(facepath.Prefix("user", "account")+"/auth", helper.UserGuard()...)
	{
		ra2.DELETE("/tokens", api.Logout)
		ra2.PUT("/passwords", api.ChangePwd)
	}
}
