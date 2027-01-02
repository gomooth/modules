package userapi

import (
	"github.com/gin-gonic/gin"

	"server-api/modules/account/userapi/auth"
)

// Register 挂载用户端路由（面壳：域 Register 组合）。
// 端口 HTTP 缓存：受保护路由在守卫链尾（helper.UserGuard()/helper.AdminGuard()），
// 公开路由经 registry 面级件挂载。
func Register(router *gin.Engine) {
	auth.Register(router)

	// NOTE: 域 Register 在此组合（import + 调用；受保护组的中间件组合留面壳）

}
