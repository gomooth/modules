package openapi

import (
	"github.com/gin-gonic/gin"

	"server-api/internal/global"
	"server-api/modules/account/internal/helper"
	accountmw "server-api/modules/account/internal/middleware"
)

// Guard 开放面完整鉴权链（组合单点：SignDebug 在前、AppID+时间窗+状态+签名
// 在后——与重构前 system 域路由分组内联组合形态一致，零语义变化）。
// 首环写受保护路由标记（供引擎级的匿名缓存件识别）；链尾按 [server.openapi.cache]
// 追加 HTTP 缓存（启用且含受保护规则时才挂；恒按应用维度，取已验签的上下文身份）。
// 供 facade 出口转发（跨模块消费）与 account 自有 openapi 面共用——
// 改开放面安全策略只动这里（单实现双出口）。
func Guard() []gin.HandlerFunc {
	chain := []gin.HandlerFunc{accountmw.ProtectedRouteMark, SignDebug(), Auth()}
	if cache, ok := accountmw.HTTPCacheForOpenAPI(global.Config().Server.OpenAPI.Cache, contextAppID); ok {
		chain = append(chain, cache)
	}
	return chain
}

// GuardWithoutSign 开放面轻鉴权链（仅 AppID+状态，如获取签名凭证端点）。
// 首环同样打受保护标记；不挂缓存件（唯一路由是 POST，缓存件只作用于 GET）。
func GuardWithoutSign() []gin.HandlerFunc {
	return []gin.HandlerFunc{accountmw.ProtectedRouteMark, SignDebug(), AuthWithoutSign()}
}

// contextAppID 缓存键的应用分量：取鉴权链写入上下文的三方应用（验签已通过）。
func contextAppID(c *gin.Context) (string, bool) {
	app, err := helper.ParseOpenAPP(c)
	if err != nil || app == nil {
		return "", false
	}
	return app.AppID, true
}
