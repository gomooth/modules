// Package times 开放面系统时间域：三方签名 timestamp 校准用服务器时间。
package times

import (
	"github.com/gin-gonic/gin"
)

// Register 系统时间域路由（收面壳预建受保护组）。
func Register(protected gin.IRouter) {
	api := new(Controller)
	protected.GET("/times/current", api.Current)
}
