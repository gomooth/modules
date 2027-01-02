package signatures

import (
	"github.com/gin-gonic/gin"

	"server-api/modules/account/internal/helper"
	svc "server-api/modules/account/internal/service/openapi/signatures"
)

// Controller 开放面签名域控制器。
type Controller struct{}

// Sign 按请求头计算三方请求签名（联调核对签名用）。
func (c *Controller) Sign(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	h, err := helper.ParseHeader(ctx)
	if err != nil {
		rru.WithError(err)
		return
	}

	res, err := new(svc.Service).Sign(ctx, h)
	if err != nil {
		rru.WithError(err)
		return
	}
	rru.Retrieve(res)
}
