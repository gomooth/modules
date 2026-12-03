package audit

import (
	"github.com/gin-gonic/gin"
	"github.com/gomooth/xerror"

	auditsvc "server-api/modules/audit/internal/service/admin/audit"
	"server-api/shared/ecode"
	"server-api/shared/lang"
)

// Controller 审计查询控制器（空结构体惯例）。
type Controller struct{}

// List 分页查询审计日志（GET /audits；page/page_size/user_id/route/start/end）。
func (c *Controller) List(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)

	var in auditsvc.ListRequest
	if err := ctx.ShouldBindQuery(&in); nil != err {
		// 绑定失败（如 page=abc/溢出形态）映射 10001 语义错误，
		// 不透传裸 err（restful 无 XError 映射为裸 500）。
		rru.WithError(xerror.NewXCode(ecode.ErrorBadRequest))
		return
	}

	res, err := new(auditsvc.Service).List(ctx.Request.Context(), &in)
	if nil != err {
		rru.WithError(err)
		return
	}

	rru.Retrieve(res)
}
