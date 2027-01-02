package roles

import (
	"context"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/httpcontext"
	"github.com/gomooth/utils/valutil"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/modules/account"
	"server-api/modules/rbac/internal/ecode"
	menusSvc "server-api/modules/rbac/internal/service/admin/menus"
	svc "server-api/modules/rbac/internal/service/admin/roles"
	"server-api/shared/lang"
)

// Controller Roles管理（域包薄层：参数解析与响应封装）。
type Controller struct {
}

// Paginate 角色分页列表。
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

// Create 新建角色（标题唯一；保留名 super 拒建）。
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

	entity, err := new(svc.Service).Create(ctx.Request.Context(), &in)
	if nil != err {
		rru.WithError(err)
		return
	}

	rru.Post(entity)
}

// Detail 角色详情。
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

// Modify 修改角色（标题改判唯一冲突；保留名 super 只放行备注与数据范围类字段）。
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

	entity, err := new(svc.Service).Modify(ctx.Request.Context(), uint(id), &in)
	if nil != err {
		rru.WithError(err)
		return
	}

	rru.Post(entity)
}

// Delete 删除角色（软删）。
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

// Authorization 角色授权快照（菜单 id 集 + 权限点 id 集，各升序；授权界面回显）。
func (c *Controller) Authorization(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)

	id := valutil.Int(ctx.Param("id"))
	if id <= 0 {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError))
		return
	}

	snapshot, err := new(svc.Service).Authorization(ctx.Request.Context(), uint(id))
	if nil != err {
		rru.WithError(err)
		return
	}

	rru.Retrieve(snapshot)
}

// ReplaceAuthorization 角色授权全量替换（菜单绑定与权限点绑定单事务双写；
// 操作者=当前登录用户，授权边界在 service/dao 判定：非 super 不得新增自身
// 未持有的权限点；保留角色 super 的授权不可替换；勾选页面须连同入口权限点
// 一并授权）。
func (c *Controller) ReplaceAuthorization(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)

	htx, err := httpcontext.Parse(ctx)
	if err != nil || htx == nil || htx.User() == nil || htx.User().GetID() == 0 {
		rru.WithError(xerror.NewXCode(xcode.Unauthorized))
		return
	}
	actorID := htx.User().GetID()

	id := valutil.Int(ctx.Param("id"))
	if id <= 0 {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError))
		return
	}

	var in svc.AuthorizationSnapshot
	if err := ctx.ShouldBindJSON(&in); nil != err {
		rru.WithError(err)
		return
	}

	if err := in.Validate(); nil != err {
		rru.WithError(err)
		return
	}

	if err := new(svc.Service).ReplaceAuthorization(ctx.Request.Context(), actorID, uint(id), &in); nil != err {
		rru.WithError(err)
		return
	}

	rru.WithMessage("替换成功")
}

// UserRoles 用户当前角色列表。
func (c *Controller) UserRoles(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)

	userID := valutil.Int(ctx.Param("userID"))
	if userID <= 0 {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError))
		return
	}

	// 复用 profile 出口形态（角色列表）
	p, err := new(svc.Service).Profile(ctx.Request.Context(), uint(userID))
	if nil != err {
		rru.WithError(err)
		return
	}

	rru.Retrieve(p.Roles)
}

// ReplaceUserRoles 用户-角色全量替换（操作者=当前登录用户，授权边界在
// service/dao 判定：非 super 不得授 super 或改动 super 持有人的角色集、只能
// 授自己持有的角色；任何人不得移除自己的 super 角色）。
func (c *Controller) ReplaceUserRoles(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)

	htx, err := httpcontext.Parse(ctx)
	if err != nil || htx == nil || htx.User() == nil || htx.User().GetID() == 0 {
		rru.WithError(xerror.NewXCode(xcode.Unauthorized))
		return
	}
	actorID := htx.User().GetID()

	userID := valutil.Int(ctx.Param("userID"))
	if userID <= 0 {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError))
		return
	}

	var in svc.ReplaceUserRolesRequest
	if err := ctx.ShouldBindJSON(&in); nil != err {
		rru.WithError(err)
		return
	}

	if err := in.Validate(); nil != err {
		rru.WithError(err)
		return
	}
	if err := ensureUserExists(ctx.Request.Context(), int64(userID)); nil != err {
		rru.WithError(err)
		return
	}

	if err := new(svc.Service).ReplaceUserRoles(ctx.Request.Context(), actorID, uint(userID), in.RoleIDs); nil != err {
		rru.WithError(err)
		return
	}

	rru.WithMessage("替换成功")
}

// UserPermissions 用户直授权限点列表（仅直授集，不含经角色获得的权限点；
// 与角色授权取并集参与授权）。
func (c *Controller) UserPermissions(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)

	userID := valutil.Int(ctx.Param("userID"))
	if userID <= 0 {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError))
		return
	}

	if err := ensureUserExists(ctx.Request.Context(), int64(userID)); nil != err {
		rru.WithError(err)
		return
	}

	list, err := new(svc.Service).UserPermissions(ctx.Request.Context(), uint(userID))
	if nil != err {
		rru.WithError(err)
		return
	}

	rru.Retrieve(list)
}

// ReplaceUserPermissions 用户直授权限全量替换（操作者=当前登录用户，授权边界在
// service/dao 判定：目标持 super 时非 super 不得触碰；非 super 只能新增自身持有
// 的权限点；收回不受限）。
func (c *Controller) ReplaceUserPermissions(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)

	htx, err := httpcontext.Parse(ctx)
	if err != nil || htx == nil || htx.User() == nil || htx.User().GetID() == 0 {
		rru.WithError(xerror.NewXCode(xcode.Unauthorized))
		return
	}
	actorID := htx.User().GetID()

	userID := valutil.Int(ctx.Param("userID"))
	if userID <= 0 {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError))
		return
	}

	var in svc.ReplaceUserPermissionsRequest
	if err := ctx.ShouldBindJSON(&in); nil != err {
		rru.WithError(err)
		return
	}

	if err := in.Validate(); nil != err {
		rru.WithError(err)
		return
	}
	if err := ensureUserExists(ctx.Request.Context(), int64(userID)); nil != err {
		rru.WithError(err)
		return
	}

	if err := new(svc.Service).ReplaceUserPermissions(ctx.Request.Context(), actorID, uint(userID), in.PermissionIDs); nil != err {
		rru.WithError(err)
		return
	}

	rru.WithMessage("替换成功")
}

// batchUserRolesRequest 批量查询用户角色的查询串请求。
type batchUserRolesRequest struct {
	UserIDs string `form:"userIds"`
}

// BatchUserRoles 批量查询用户角色（userIds 逗号分隔，≤200 个，去重；条目
// 按 userId 升序，无角色用户返回空角色条目）。
func (c *Controller) BatchUserRoles(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)

	var in batchUserRolesRequest
	if err := ctx.ShouldBindQuery(&in); nil != err {
		rru.WithError(err)
		return
	}

	userIDs, err := parseBatchUserIDs(in.UserIDs)
	if nil != err {
		rru.WithError(err)
		return
	}

	items, err := new(svc.Service).RolesOfUsers(ctx.Request.Context(), userIDs)
	if nil != err {
		rru.WithError(err)
		return
	}

	rru.Retrieve(items)
}

// maxBatchUserIDs 批量查询单次用户数上限。
const maxBatchUserIDs = 200

// parseBatchUserIDs userIds 逗号分隔解析：逐段须为正整数、至多 200 个、去重
// （非正、非数字或超上限均按请求参数错误拒绝）。
func parseBatchUserIDs(raw string) ([]uint, error) {
	parts := strings.Split(raw, ",")
	if len(parts) > maxBatchUserIDs {
		return nil, xerror.NewXCode(xcode.RequestParamError)
	}
	seen := make(map[uint]struct{}, len(parts))
	ids := make([]uint, 0, len(parts))
	for _, part := range parts {
		v, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || v <= 0 {
			return nil, xerror.NewXCode(xcode.RequestParamError)
		}
		id := uint(v)
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids, nil
}

// Profile 当前登录者角色与权限集+菜单树（前端动态路由数据源）。
func (c *Controller) Profile(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)

	user, err := httpcontext.Parse(ctx)
	if err != nil || user.User() == nil || user.User().GetID() == 0 {
		rru.WithError(xerror.NewXCode(xcode.Unauthorized))
		return
	}
	userID := user.User().GetID()

	p, err := new(svc.Service).Profile(ctx.Request.Context(), userID)
	if nil != err {
		rru.WithError(err)
		return
	}

	// 菜单树（menus 能力包——前端动态路由；super=全量启用菜单）
	menuTree, err := new(menusSvc.Service).MenusOfUser(ctx.Request.Context(), userID)
	if nil != err {
		rru.WithError(err)
		return
	}

	rru.Retrieve(ProfilePayload{Roles: p.Roles, Permissions: p.Permissions, IsSuper: p.IsSuper, Menus: menuTree})
}

// ProfilePayload profile 响应聚合（roles 域聚合 menus 能力包——面层组合）。
type ProfilePayload struct {
	Roles       []svc.RoleBrief     `json:"roles"`
	Permissions []svc.PermBrief     `json:"permissions"`
	IsSuper     bool                `json:"isSuper"`
	Menus       []menusSvc.MenuNode `json:"menus"`
}

// ensureUserExists 目标用户存在性校验（换绑与直授共用；经 account facade 只读查询）。
func ensureUserExists(ctx context.Context, userID int64) error {
	briefs, err := account.Facade.UserBriefs(ctx, userID)
	if err != nil {
		return err
	}
	if len(briefs) == 0 {
		return xerror.NewXCode(ecode.RbacUserNotFound)
	}
	return nil
}
