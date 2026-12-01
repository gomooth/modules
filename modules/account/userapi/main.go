package userapi

import (
	"github.com/gin-gonic/gin"

	"server-api/modules/account/userapi/auth"
)

// Register 挂载用户端路由（面壳：域 Register 组合）。
// 端口 HTTP 缓存已归位端口装配（经 registry 注册面级件，B 波 spec D4）。
func Register(router *gin.Engine) {
	auth.Register(router)

	// NOTE: 域 Register 在此组合（import + 调用；受保护组的中间件组合留面壳）
}
