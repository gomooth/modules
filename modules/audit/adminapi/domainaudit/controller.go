package domainaudit

import (
	"github.com/gin-gonic/gin"
	"github.com/gomooth/xerror"

	domainauditsvc "server-api/modules/audit/internal/service/admin/domainaudit"
	"server-api/shared/ecode"
	"server-api/shared/lang"
)

// Controller 领域审计控制器（空结构体惯例）。
type Controller struct{}

// List 分页查询领域审计日志（GET /domain-audits；page/page_size/object_type/
// object_id/action_type/actor_id/account/start/end）。
func (c *Controller) List(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)

	var in domainauditsvc.ListRequest
	if err := ctx.ShouldBindQuery(&in); nil != err {
		// 绑定失败（如 page=abc/溢出形态）映射 10001 语义错误，
		// 不透传裸 err（restful 无 XError 映射为裸 500）。
		rru.WithError(xerror.NewXCode(ecode.ErrorBadRequest))
		return
	}

	res, err := new(domainauditsvc.Service).List(ctx.Request.Context(), &in)
	if nil != err {
		rru.WithError(err)
		return
	}

	rru.Retrieve(res)
}

// Facets 筛选项词表（GET /domain-audits/facets；对象类型与动作类型取值集合）。
func (c *Controller) Facets(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)

	res, err := new(domainauditsvc.Service).Facets(ctx.Request.Context())
	if nil != err {
		rru.WithError(err)
		return
	}

	rru.Retrieve(res)
}

// Export 流式导出（GET /domain-audits/export；format=csv|json 缺省 csv）。
// 校验与超限拒绝发生在写出前——失败走标准 JSON 错误体；响应头一经写出
// （onHeaders 回调）流不可回退，中途失败由 service 记 Warn 收尾。
func (c *Controller) Export(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)

	var in domainauditsvc.ExportRequest
	if err := ctx.ShouldBindQuery(&in); nil != err {
		rru.WithError(xerror.NewXCode(ecode.ErrorBadRequest))
		return
	}

	err := new(domainauditsvc.Service).Export(ctx.Request.Context(), &in, ctx.Writer,
		func(contentType, filename string) {
			ctx.Header("Content-Type", contentType)
			ctx.Header("Content-Disposition", `attachment; filename="`+filename+`"`)
		})
	if nil != err && !ctx.Writer.Written() {
		rru.WithError(err)
		return
	}
}
