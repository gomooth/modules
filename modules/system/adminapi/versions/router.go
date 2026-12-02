// Package versions 管理端版本信息域：构建参数与运行环境回显（管理面专用，
// 不对三方开放面暴露——构建信息外部暴露面收敛）。
package versions

import (
	"github.com/gin-gonic/gin"
)

// Register 版本信息域路由（收面壳预建受保护组）。
func Register(protected gin.IRouter) {
	api := new(Controller)
	protected.GET("/versions/current", api.Current)
}
