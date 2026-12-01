package openapi

import (
	"github.com/gin-gonic/gin"
)

// Guard 开放面完整鉴权链（组合单点：SignDebug 在前、AppID+时间窗+状态+签名
// 在后——与重构前 system 域路由分组内联组合形态一致，零语义变化）。
// 供 facade 出口转发（跨模块消费）与 account 自有 openapi 面共用——
// 改开放面安全策略只动这里（spec D1「单实现双出口」）。
func Guard() []gin.HandlerFunc {
	return []gin.HandlerFunc{SignDebug(), Auth()}
}

// GuardWithoutSign 开放面轻鉴权链（仅 AppID+状态，如获取签名凭证端点）。
func GuardWithoutSign() []gin.HandlerFunc {
	return []gin.HandlerFunc{SignDebug(), AuthWithoutSign()}
}
