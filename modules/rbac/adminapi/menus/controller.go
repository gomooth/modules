package menus

import (
	"github.com/gin-gonic/gin"
	"github.com/gomooth/utils/valutil"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	svc "server-api/modules/rbac/internal/service/admin/menus"
	"server-api/shared/lang"
)

// Controller 菜单域控制器。
type Controller struct{}

// Tree 菜单全树。
func (c *Controller) Tree(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)
	tree, err := new(svc.Service).Tree(ctx.Request.Context())
	if nil != err {
		rru.WithError(err)
		return
	}
	rru.Retrieve(tree)
}

// Create 创建菜单。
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

// Detail 菜单详情。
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

// Modify 修改菜单。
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

// Delete 删除菜单。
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

// RoleMenus 角色当前菜单 id 集（回显）。
func (c *Controller) RoleMenus(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)
	id := valutil.Int(ctx.Param("id"))
	if id <= 0 {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError))
		return
	}
	ids, err := new(svc.Service).MenusOfRole(ctx.Request.Context(), uint(id))
	if nil != err {
		rru.WithError(err)
		return
	}
	rru.Retrieve(ids)
}

// ReplaceRoleMenus 角色-菜单全量替换。
func (c *Controller) ReplaceRoleMenus(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)
	id := valutil.Int(ctx.Param("id"))
	if id <= 0 {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError))
		return
	}

	var in svc.ReplaceRoleMenusRequest
	if err := ctx.ShouldBindJSON(&in); nil != err {
		rru.WithError(err)
		return
	}

	if err := new(svc.Service).ReplaceRoleMenus(ctx.Request.Context(), uint(id), in.MenuIDs); nil != err {
		rru.WithError(err)
		return
	}
	rru.WithMessage("替换成功")
}
