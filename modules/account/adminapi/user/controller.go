package user

import (
	"github.com/gin-gonic/gin"
	"github.com/gomooth/utils/valutil"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/modules/account/internal/helper"
	svc "server-api/modules/account/internal/service/admin/user"
)

// Controller 管理端用户域控制器。
type Controller struct{}

// validateErr 校验错误出口：已携带业务码的错误原样透传（如邮箱格式 11015），
// 纯消息错误（CodeNone）折通用参数码。
func validateErr(err error) error {
	if xe, ok := xerror.AsXError(err); ok && xe.ErrorCode() != xcode.CodeNone {
		return err
	}

	return xerror.NewXCode(xcode.RequestParamError, err.Error())
}

// Paginate 分页查询用户列表。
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

// Create 创建用户。
func (c *Controller) Create(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	var in svc.CreateRequest
	if err := ctx.ShouldBindJSON(&in); nil != err {
		rru.WithError(err)
		return
	}

	if err := in.Validate(); nil != err {
		rru.WithError(validateErr(err))
		return
	}

	record, err := new(svc.Service).Create(ctx.Request.Context(), &in)
	if nil != err {
		rru.WithError(err)
		return
	}

	rru.Post(record)
}

// Modify 修改用户信息。
func (c *Controller) Modify(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	var in svc.ModifyRequest
	if err := ctx.ShouldBindJSON(&in); nil != err {
		rru.WithError(err)
		return
	}

	if err := in.Validate(); nil != err {
		rru.WithError(validateErr(err))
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

// Delete 删除用户（软删）。
func (c *Controller) Delete(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	id := valutil.Int(ctx.Param("id"))
	if id <= 0 {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError, "id 必须大于 0"))
		return
	}

	if err := new(svc.Service).Delete(ctx.Request.Context(), uint(id)); nil != err {
		rru.WithError(err)
		return
	}

	rru.Delete(nil)
}
