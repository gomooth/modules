package user

import (
	"github.com/gin-gonic/gin"
	"github.com/gomooth/utils/valutil"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/modules/account/internal/helper"
	svc "server-api/modules/account/internal/service/admin/user"
)

type Controller struct{}

func (c *Controller) Paginate(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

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

func (c *Controller) Create(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	var in svc.CreateRequest
	if err := ctx.ShouldBindJSON(&in); nil != err {
		rru.WithError(err)
		return
	}

	if err := in.Validate(); nil != err {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError, err.Error()))
		return
	}

	record, err := new(svc.Service).Create(ctx.Request.Context(), &in)
	if nil != err {
		rru.WithError(err)
		return
	}

	rru.Post(record)
}

func (c *Controller) Modify(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	var in svc.ModifyRequest
	if err := ctx.ShouldBindJSON(&in); nil != err {
		rru.WithError(err)
		return
	}

	if err := in.Validate(); nil != err {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError, err.Error()))
		return
	}

	id := valutil.Int(ctx.Param("id"))
	record, err := new(svc.Service).Modify(ctx.Request.Context(), uint(id), &in)
	if nil != err {
		rru.WithError(err)
		return
	}

	rru.Post(record)
}
