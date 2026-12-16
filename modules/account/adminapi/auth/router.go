package auth

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"

	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/account/internal/helper"
	accountmw "server-api/modules/account/internal/middleware"
	"server-api/shared/facepath"
)

// Register 管理端认证域路由分组（面壳 main.go NOTE 锚组合；认证域例外：
// 公开+受保护两组域内自建）。
func Register(router gin.IRouter) {
	api := Controller{}

	// 登记给授权模块的本人自助路由放行用：与下面路由定义同一表达式、同在
	// 挂载期求值（隔离模式运行时决定）；先于任何守卫构造求值——消费方若在
	// 构造期读取登记表，登记晚于构造就会漏。重复登记由 registry 去重（挂载
	// 闭包可被多次调用：测试与权限点同步的临时引擎）
	registry.RegisterSelfServiceRoute(registry.PortAdmin, http.MethodDelete, facepath.Prefix("admin", "account")+"/auth/tokens")
	registry.RegisterSelfServiceRoute(registry.PortAdmin, http.MethodPut, facepath.Prefix("admin", "account")+"/auth/passwords")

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
