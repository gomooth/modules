package signatures

import (
	"github.com/gin-gonic/gin"

	mw "server-api/modules/account/internal/middleware/openapi"
	"server-api/shared/facepath"
)

// Register 开放面签名自检域路由分组（面壳 main.go NOTE 锚组合）。
func Register(router gin.IRouter) {
	api := new(Controller)

	// 仅需 AppID 验证的路由（不需要签名校验；组合单点 mw.GuardWithoutSign）
	rs := router.Group(facepath.Prefix("openapi", "account")+"/signatures", mw.GuardWithoutSign()...)
	{
		rs.POST("", api.Sign)
	}
}
