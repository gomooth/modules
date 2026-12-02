package openapi

import (
	"github.com/gin-gonic/gin"

	"server-api/modules/account/openapi/signatures"
)

// Register 挂载开放面路由（面壳：域 Register 组合）。
// 端口探针（/ping /healthz /readyz /endpoint）已上移装配层注册
// （cmd/server 经 registry 登记探针子集，无 /storage 静态）；
// 面级中间件（限流/请求缓存）归 openapiport 端口装配。
func Register(router *gin.Engine) {
	// NOTE: 域 Register 在此组合（import + 调用；受保护组的中间件组合留面壳）
	signatures.Register(router)
}
