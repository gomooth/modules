package departments

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/httpcontext"
	"github.com/gomooth/utils/valutil"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	svc "server-api/modules/rbac/internal/service/admin/departments"
	"server-api/shared/lang"
)

// Controller 部门域控制器。
type Controller struct{}

// Tree 部门树（数据权限过滤自举）。
func (c *Controller) Tree(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)

	user, err := httpcontext.Parse(ctx)
	if err != nil || user.User() == nil || user.User().GetID() == 0 {
		rru.WithError(xerror.NewXCode(xcode.Unauthorized))
		return
	}

	tree, err := new(svc.Service).Tree(ctx.Request.Context(), user.User().GetID())
	if nil != err {
		rru.WithError(err)
		return
	}
	rru.Retrieve(tree)
}

// Create 创建部门。
func (c *Controller) Create(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)

	var in svc.CreateRequest
	if err := ctx.ShouldBindJSON(&in); nil != err {
		rru.WithError(err)
		return
	}
	if err := in.Validate(); nil != err {
		rru.WithError(err)
		return
	}

	created, err := new(svc.Service).Create(ctx.Request.Context(), &in)
	if nil != err {
		rru.WithError(err)
		return
	}
	rru.Post(created)
}

// Detail 部门详情。
func (c *Controller) Detail(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)
	id := valutil.Int(ctx.Param("id"))
	if id <= 0 {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError))
		return
	}
	got, err := new(svc.Service).First(ctx.Request.Context(), uint(id))
	if nil != err {
		rru.WithError(err)
		return
	}
	rru.Retrieve(got)
}

// Modify 修改部门。
func (c *Controller) Modify(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)
	id := valutil.Int(ctx.Param("id"))
	if id <= 0 {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError))
		return
	}

	var in svc.ModifyRequest
	if err := ctx.ShouldBindJSON(&in); nil != err {
		rru.WithError(err)
		return
	}
	if err := in.Validate(); nil != err {
		rru.WithError(err)
		return
	}

	modified, err := new(svc.Service).Modify(ctx.Request.Context(), uint(id), &in)
	if nil != err {
		rru.WithError(err)
		return
	}
	rru.Post(modified)
}

// Delete 删除部门（需无子部门）。
func (c *Controller) Delete(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)
	id := valutil.Int(ctx.Param("id"))
	if id <= 0 {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError))
		return
	}
	if err := new(svc.Service).Delete(ctx.Request.Context(), uint(id)); nil != err {
		rru.WithError(err)
		return
	}
	rru.Delete(nil)
}

// UserDepartments 用户当前部门绑定（含主部门标记）。
func (c *Controller) UserDepartments(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)
	userID := valutil.Int(ctx.Param("userID"))
	if userID <= 0 {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError))
		return
	}

	depts, err := userDepartmentsOf(ctx.Request.Context(), uint(userID))
	if nil != err {
		rru.WithError(err)
		return
	}
	rru.Retrieve(depts)
}

// ReplaceUserDepartments 用户-部门绑定全量替换。
func (c *Controller) ReplaceUserDepartments(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)
	userID := valutil.Int(ctx.Param("userID"))
	if userID <= 0 {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError))
		return
	}

	var in svc.ReplaceUserDepartmentsRequest
	if err := ctx.ShouldBindJSON(&in); nil != err {
		rru.WithError(err)
		return
	}

	if err := in.Validate(); nil != err {
		rru.WithError(err)
		return
	}

	if err := new(svc.Service).ReplaceUserDepartments(ctx.Request.Context(), uint(userID), in.Departments); nil != err {
		rru.WithError(err)
		return
	}
	rru.WithMessage("替换成功")
}

// SetRoleScope 角色数据权限设置。
func (c *Controller) SetRoleScope(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)
	id := valutil.Int(ctx.Param("id"))
	if id <= 0 {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError))
		return
	}

	var in svc.RoleScopeRequest
	if err := ctx.ShouldBindJSON(&in); nil != err {
		rru.WithError(err)
		return
	}

	if err := new(svc.Service).SetRoleScope(ctx.Request.Context(), uint(id), &in); nil != err {
		rru.WithError(err)
		return
	}
	rru.WithMessage("设置成功")
}

// userDepartmentsOf 用户绑定列表（dao 查询经 service 出口形态）。
func userDepartmentsOf(ctx context.Context, userID uint) (any, error) {
	return new(bindService).userDepartments(ctx, userID)
}
