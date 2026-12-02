package times

import (
	"github.com/gin-gonic/gin"

	svc "server-api/modules/system/internal/service/openapi/times"
	"server-api/shared/lang"
)

// Controller 系统时间域控制器。
type Controller struct{}

// Current 服务器当前时间（受保护：开放面完整鉴权链）。
func (c *Controller) Current(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)
	res, err := new(svc.Service).Current(ctx.Request.Context())
	if err != nil {
		rru.WithError(err)
		return
	}
	rru.Retrieve(res)
}
