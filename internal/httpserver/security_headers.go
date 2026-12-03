package httpserver

import (
	"github.com/gin-gonic/gin"
)

// SecurityHeaders 安全响应头中间件（协议级，三端口共用）。没有它端口响应
// 不带任何安全头：浏览器可以自行猜测响应的类型，响应页面也可以被嵌进别的
// 站点的框架页。三个头在后续处理开始前设置，任何应答都带着——含 CORS 预检
// 应答与各件的中止应答（如请求体超限的 413、panic 的 500）：
//   - X-Content-Type-Options: nosniff——禁止浏览器按其他类型解析响应；
//   - X-Frame-Options: DENY——禁止被嵌入框架页；
//   - Content-Security-Policy: default-src 'none'; frame-ancestors 'none'
//     ——接口响应不加载任何资源；静态目录（/storage）上万一出现带脚本的
//     HTML 或 SVG，脚本也不执行。
//
// 挂载位次：Recovery 之后、其余各件之外层。CORS 中间件应答预检请求时会
// 中止后续处理，头必须在它之前设好，预检应答才带得上。
//
// Strict-Transport-Security 不在此设置：TLS 终结在反向代理，由代理层加
// （见 docs/deployment.md「安全响应头」）。
func SecurityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		c.Next()
	}
}
