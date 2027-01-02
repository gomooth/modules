package adminapi

import (
	"github.com/gin-gonic/gin"

	"server-api/modules/account/adminapi/auth"
	"server-api/modules/account/adminapi/file"
	"server-api/modules/account/adminapi/oidc"
	"server-api/modules/account/adminapi/user"
	"server-api/modules/account/internal/helper"
	"server-api/shared/facepath"
)

// Register 挂载管理端路由（面壳：域 Register 组合 + 受保护组）。
// 端口 HTTP 缓存：受保护路由在守卫链尾（helper.UserGuard()/helper.AdminGuard()），
// 公开路由经 registry 面级件挂载；
// 前缀经 facepath（端口隔离模式运行时决定，与 mooth 生成形态前缀同构）。
func Register(router *gin.Engine) {
	auth.Register(router) // 认证域：公开+受保护组域内自建

	// 受保护组：仅喂业务域（安全组合单点 helper.AdminGuard， 反目标）
	ra := router.Group(facepath.Prefix("admin", "account"), helper.AdminGuard()...)

	// OIDC 域：[modules.account.oidc].enabled 启动态门控（缺省关=不挂路由不登记
	// 豁免；表随基线建）；公开组域内自建，自助/管理路由收受保护组
	if helper.OIDCEnabled() {
		oidc.Register(router, ra)
	}

	user.Register(ra)
	file.Register(ra)

	// NOTE: 域 Register 在此组合（import + 调用；受保护组的中间件组合留面壳）

}
