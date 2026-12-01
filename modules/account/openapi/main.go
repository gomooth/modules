package openapi

import (
	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"

	"server-api/internal/global"
	"server-api/modules/account/openapi/system"
	health "server-api/shared/health/api"
)

// Register 挂载开放面路由（面壳：健康探针 + 域 Register 组合）。
// 面级中间件（限流/请求缓存）已归位 openapiport 端口装配（B 波 spec D4）。
func Register(router *gin.Engine) {
	// 面壳探针路由（原 health.go 内联；/healthz /readyz 供 K8s/负载均衡就绪探测）
	ctrl := new(health.Controller)
	router.GET("/ping", ctrl.Ping)
	router.GET("/healthz", ctrl.Liveness)
	router.GET("/readyz", ctrl.Readiness)
	router.Any("/endpoint", middleware.HttpPrinter(global.Log), ctrl.Endpoint)

	system.Register(router)

	// NOTE: 域 Register 在此组合（import + 调用；受保护组的中间件组合留面壳）
}
