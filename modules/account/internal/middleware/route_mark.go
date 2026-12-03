package middleware

import (
	"reflect"
	"runtime"

	"github.com/gin-gonic/gin"
)

// ProtectedRouteKey gin 上下文键：请求所在路由挂了鉴权守卫链。
const ProtectedRouteKey = "__protected_route"

var protectedRouteMarkName = runtime.FuncForPC(reflect.ValueOf(ProtectedRouteMark).Pointer()).Name()

// ProtectedRouteMark 鉴权守卫链首环（顶层函数、非闭包，供路由分类按函数名识别）：
// 写入受保护路由标记后继续执行后续处理链。
func ProtectedRouteMark(c *gin.Context) {
	c.Set(ProtectedRouteKey, true)
	c.Next()
}

// RouteGuarded 判断当前请求匹配到的路由处理链是否包含受保护路由标记环。
// 引擎级 Use 中间件先于守卫链执行、读不到运行期写入的上下文标记，故按处理链组成在守卫链执行前判定。
func RouteGuarded(c *gin.Context) bool {
	if c == nil {
		return false
	}
	for _, name := range c.HandlerNames() {
		if name == protectedRouteMarkName {
			return true
		}
	}
	return false
}
