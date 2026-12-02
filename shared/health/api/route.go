package api

import (
	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"

	"server-api/internal/global"
)

// Register 挂载健康检查与静态资源（每个端口引擎各自挂载一次）。
func Register(router *gin.Engine) {
	// 静态文件
	router.Static("/storage", "storage/public")

	RegisterProbes(router)
}

// RegisterProbes 挂载健康探针子集（四条端口级探针，无 /storage 静态）。
// 供端口装配层按需注册（先例：openapi 机器面不挂静态资源）。
func RegisterProbes(router *gin.Engine) {
	// 健康检查
	healthCtrl := new(Controller)
	router.GET("/ping", healthCtrl.Ping)
	router.GET("/healthz", healthCtrl.Liveness)
	router.GET("/readyz", healthCtrl.Readiness)

	// 数据接收端点
	router.Any("/endpoint", middleware.HttpPrinter(global.Log), healthCtrl.Endpoint)
}
