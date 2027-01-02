package stream

import (
	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/sse"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	svc "server-api/modules/example/internal/service/admin/stream"
	"server-api/shared/ecode"
	"server-api/shared/lang"
)

// Controller 事件流演示域控制器。
type Controller struct{}

// Demo 演示事件流（GET /stream/demo?count=N；受保护）：参数绑定与校验先于写头——
// 头一旦发出就不能再改状态码；写头后把流交给 service，handler 返回后不再写响应体。
func (c *Controller) Demo(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)

	var in svc.DemoRequest
	if err := ctx.ShouldBindQuery(&in); err != nil {
		rru.WithError(xerror.NewXCode(ecode.ErrorBadRequest))
		return
	}
	if err := in.Validate(); err != nil {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError, err.Error()))
		return
	}
	count := 3
	if in.Count != nil {
		count = *in.Count
	}

	sse.SetHeaders(ctx)
	// 流式写出的错误（含客户端断开）在 service 内安静收口
	_ = new(svc.Service).Stream(ctx.Request.Context(), sse.Cursor(ctx), count, ctx.Writer)
}
