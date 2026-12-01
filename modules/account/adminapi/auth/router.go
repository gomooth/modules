package auth

import (
	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"

	"server-api/internal/global"
	"server-api/modules/account/internal/helper"
	accountmw "server-api/modules/account/internal/middleware"
	"server-api/shared/facepath"
)

// Register 管理端认证域路由分组（面壳 main.go NOTE 锚组合；认证域例外：
// 公开+受保护两组域内自建）。
func Register(router gin.IRouter) {
	api := Controller{}

	// 公开：登录（两级限流防爆破：IP 级 + IP+账号级；enabled 缺省=开）
	ra := router.Group(
		facepath.Prefix("admin", "account")+"/auth",
		middleware.RESTFul(global.ApiVersionLatest),
	)
	ra.Use(accountmw.LoginRateLimit("admin")...)
	{
		ra.POST("/tokens", api.Token)
		ra.POST("/tokens/refresh", api.RefreshToken) // 刷新凭证（凭 refresh token 本身认证）
	}

	// 认证：登出 + 改密（与面壳受保护组同款组合，单点 helper.AdminGuard）
	ra2 := router.Group(facepath.Prefix("admin", "account")+"/auth", helper.AdminGuard()...)
	{
		ra2.DELETE("/tokens", api.Logout)
		ra2.PUT("/passwords", api.ChangePwd)
	}
}
