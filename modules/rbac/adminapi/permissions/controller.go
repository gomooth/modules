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

// Paginate 权限点分页列表。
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

// Detail 权限点详情。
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

// Sync 路由权限点同步（扫管理端全路由增量入库；另一实例同步进行中报 101016）。
func (c *Controller) Sync(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)

	result, err := new(svc.Service).Sync(ctx.Request.Context())
	if nil != err {
		rru.WithError(err)
		return
	}

	rru.Retrieve(result)
}

// Modify 修改权限点（名称与启停全量替换 + 归属菜单三态）。
func (c *Controller) Modify(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)

	id := valutil.Int(ctx.Param("id"))
	if id <= 0 {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError))
		return
	}

	var in svc.ModifyPermissionRequest
	if err := ctx.ShouldBindJSON(&in); nil != err {
		rru.WithError(err)
		return
	}

	if err := in.Validate(); nil != err {
		rru.WithError(err)
		return
	}

	entity, err := new(svc.Service).Modify(ctx.Request.Context(), uint(id), &in)
	if nil != err {
		rru.WithError(err)
		return
	}

	rru.Post(entity)
}
