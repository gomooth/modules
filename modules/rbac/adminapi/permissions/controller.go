package permissions

import (
	"github.com/gin-gonic/gin"
	"github.com/gomooth/utils/valutil"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	svc "server-api/modules/rbac/internal/service/admin/permissions"
	"server-api/shared/lang"
)

// Controller Permissions管理（域包薄层：参数解析与响应封装）。
type Controller struct {
}

func (c *Controller) Paginate(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)

	var in svc.PaginateRequest
	if err := ctx.ShouldBindQuery(&in); nil != err {
		rru.WithError(err)
		return
	}

	records, total, err := new(svc.Service).Paginate(ctx.Request.Context(), &in)
	if nil != err {
		rru.WithError(err)
		return
	}

	rru.ListWithPagination(total, records)
}

func (c *Controller) Detail(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)

	id := valutil.Int(ctx.Param("id"))
	if id <= 0 {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError))
		return
	}

	entity, err := new(svc.Service).First(ctx.Request.Context(), uint(id))
	if nil != err {
		rru.WithError(err)
		return
	}

	rru.Retrieve(entity)
}
