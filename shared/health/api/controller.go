package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	healthsvc "server-api/shared/health"
	"server-api/shared/lang"
)

// Controller 健康探针控制器（存活/就绪/兼容 ping）。
type Controller struct{}

// Ping 兼容旧 /ping 端点，返回 pong
func (c *Controller) Ping(ctx *gin.Context) {
	res := new(healthsvc.Service).Ping()
	rru := lang.NewResponse(ctx, true)
	rru.WithBody(res.Message)
}

// Liveness 存活探针，进程存活即返回 200
func (c *Controller) Liveness(ctx *gin.Context) {
	res := new(healthsvc.Service).Liveness()
	rru := lang.NewResponse(ctx, true)
	rru.Retrieve(res)
}

// Readiness 就绪探针，依赖全部可用才返回 200
func (c *Controller) Readiness(ctx *gin.Context) {
	res := new(healthsvc.Service).Readiness(ctx.Request.Context())

	if res.Status == healthsvc.Fail {
		ctx.JSON(http.StatusServiceUnavailable, res)
		return
	}

	rru := lang.NewResponse(ctx, true)
	rru.Retrieve(res)
}

// Endpoint 接受数据
func (c *Controller) Endpoint(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)
	rru.WithMessage("success")
}
