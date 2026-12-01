package system

import (
	"github.com/gin-gonic/gin"

	mw "server-api/modules/account/internal/middleware/openapi"
	"server-api/shared/facepath"
)

// Register 开放面系统域路由分组（面壳 main.go NOTE 锚组合；
// spec 见 .ai-docs/superpowers/specs/2026-11-28-face-router-cohesion-design.md）。
func Register(router gin.IRouter) {
	api := new(Controller)

	// 需要完整认证的路由（组合单点 mw.Guard：SignDebug+Auth——spec D1）
	ra := router.Group(facepath.Prefix("openapi", "account")+"/systems", mw.Guard()...)
	{
		ra.GET("/current-times", api.CurrentTime)
	}

	// 仅需 AppID 验证的路由（不需要签名校验；组合单点 mw.GuardWithoutSign）
	rs := router.Group(facepath.Prefix("openapi", "account")+"/systems", mw.GuardWithoutSign()...)
	{
		rs.POST("/signatures", api.Sign)
	}
}
