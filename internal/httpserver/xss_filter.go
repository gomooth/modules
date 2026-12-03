package httpserver

import (
	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"
	"github.com/gomooth/pkg/http/xss"

	"server-api/internal/global"
)

// XSSFilter 入参过滤器，默认不生效：全局策略为「不净化」且未配路由规则时，
// 依赖包的过滤器整件跳过——GET 查询参数与 JSON/表单/多部分表单的字符串值
// 逐字到达处理器，入库前不做 HTML 净化。XSS 的防线在输出侧：安全响应头、
// 上传类型白名单、URL scheme 校验、前端文本插值。
//
// 确需净化的富文本字段按路由与字段定点开启——在本函数追加路由字段策略，例如：
//
//	middleware.WithXSSRouteFieldPolicy("/user/articles", xss.PolicyUGC, "content")
//
// 即该路由（含子路径）的 content 按 UGC 策略净化，其余字段与其余路由仍逐字
// 放行。该选项必须排在 WithXSSGlobalPolicy 之后：路由规则的缺省策略取追加时
// 的全局策略，顺序反了会把那条路由的所有字段都净化。
// 不要用 WithXSSGlobalFieldPolicy：全局策略为「不净化」时依赖包整件跳过，该
// 选项不生效。
func XSSFilter() gin.HandlerFunc {
	return middleware.XSSFilter(
		middleware.WithXSSDebug(!global.Env().IsProd()),
		middleware.WithXSSGlobalPolicy(xss.PolicyNone),
		// 一旦把全局策略改为净化，密码字段仍免于净化
		middleware.WithXSSGlobalSkipFields("password"),
	)
}
