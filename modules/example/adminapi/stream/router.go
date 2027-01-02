// Package stream 事件流演示域（管理端）：服务端推送事件流（SSE）端点的范本——
// 参数校验先于写头、Last-Event-ID / after 续推、注释预热、end 帧收口；响应头与
// 帧写出走 pkg/http/sse，内容协商豁免在面壳挂载相位登记。
package stream

import "github.com/gin-gonic/gin"

// Register 事件流演示域路由（收面壳预建受保护组）。
func Register(protected gin.IRouter) {
	api := new(Controller)
	protected.GET("/stream/demo", api.Demo)
}
