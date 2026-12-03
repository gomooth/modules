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

// RegisterProbes 挂载健康探针子集（三条健康探针 + 请求回显端点，无 /storage 静态）。
// 供端口装配层按需注册（先例：openapi 机器面不挂静态资源）。
// 请求回显端点 /endpoint 把未脱敏的请求头与请求体写入日志，仅非生产环境挂载。
func RegisterProbes(router *gin.Engine) {
	// 健康检查
	healthCtrl := new(Controller)
	router.GET("/ping", healthCtrl.Ping)
	router.GET("/healthz", healthCtrl.Liveness)
	router.GET("/readyz", healthCtrl.Readiness)

	// 请求回显端点：调试用，生产环境不挂载（判定读当前配置，挂载是启动期动作）
	if !global.Env().IsProd() {
		router.Any("/endpoint", middleware.HttpPrinter(global.Log), healthCtrl.Endpoint)
	}
}
