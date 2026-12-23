package oidc

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"server-api/internal/registry"
	"server-api/modules/account/internal/helper"
	accountmw "server-api/modules/account/internal/middleware"
	"server-api/shared/facepath"
)

// Register 管理端 OIDC 域路由分组（面壳 main.go 门控组合；身份源域同认证域
// 形态：公开组域内自建——登录发起与回调天然公开，RESTFul + 仅 IP 级限流，
// 无 JWT 守卫；自助与管理路由收面壳传入的受保护组，不自建安全组合）。
// 回调是浏览器重定向链上的协议端点（Accept 不可约束），在域 router 登记
// RESTFul 内容协商豁免——前缀与公开组同一表达式（FullPath 相等才有生效面），
// 登记随本 Register 被面壳门控包住、与路由同生灭（关闭态零登记）。
func Register(router *gin.Engine, protected gin.IRouter) {
	api := Controller{}

	prefix := facepath.Prefix("admin", "account") + "/oidc"

	// 回调豁免：浏览器重定向链上的协议端点不经内容协商，登记精确放行
	//（消费侧 RestfulGuard 请求期读表，登记与构造序无关）
	registry.RegisterRESTFulIgnore(registry.PortAdmin, http.MethodPost, prefix+"/callback")

	// 公开：登录页身份源摘要 / 发起授权 / 回调换票（仅 IP 级限流防爆破：
	// 无账号语义可提取；限流 enabled 缺省=开，限额取 ip_per_minute）
	rp := router.Group(
		prefix,
		helper.RestfulGuard(registry.PortAdmin),
		accountmw.IPOnlyRateLimit("admin"),
	)
	{
		rp.GET("/providers/public", api.ListPublicProviders)
		rp.POST("/providers/:id/authorize", api.AuthorizeLogin)
		rp.POST("/callback", api.Callback)
	}

	// 自助：当前登录用户的本人绑定三件（登记自助路由表——出厂角色段下仅超管
	// 可达，装有授权模块的下游经其角色校验件对本表放行本人路由，同 auth 域
	// 登出/改密形态）
	registry.RegisterSelfServiceRoute(registry.PortAdmin, http.MethodGet, prefix+"/bindings/me")
	registry.RegisterSelfServiceRoute(registry.PortAdmin, http.MethodPost, prefix+"/bindings/authorize")
	registry.RegisterSelfServiceRoute(registry.PortAdmin, http.MethodDelete, prefix+"/bindings/me/:id")
	protected.GET("/oidc/bindings/me", api.MyBindings)
	protected.POST("/oidc/bindings/authorize", api.AuthorizeBind)
	protected.DELETE("/oidc/bindings/me/:id", api.UnbindMine)

	// 管理：身份源与绑定管理（AdminGuard 权限点段）
	protected.GET("/oidc/providers", api.ListProviders)
	protected.POST("/oidc/providers", api.CreateProvider)
	protected.GET("/oidc/providers/:id", api.GetProvider)
	protected.PUT("/oidc/providers/:id", api.ModifyProvider)
	protected.DELETE("/oidc/providers/:id", api.DeleteProvider)
	protected.POST("/oidc/providers/:id/test", api.TestProvider)
	protected.GET("/oidc/providers/:id/bindings", api.PaginateProviderBindings)
	protected.GET("/users/:id/oidc-bindings", api.ListUserBindings)
	protected.DELETE("/oidc/bindings/:id", api.AdminUnbind)
}
