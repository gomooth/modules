package roles

import (
	"context"
	"strings"

	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/filter"
	"server-api/modules/rbac/internal/model"
)

// Service 角色管理能力包（面适配服务，只被 adminapi import；覆盖角色
// CRUD、角色授权（菜单+权限点）合并读写、用户-角色全量替换、profile 出口
// ——管理面紧凑单域）。
type Service struct{}

// Paginate 角色分页列表。
func (s *Service) Paginate(ctx context.Context, in *PaginateRequest) ([]*entity, uint, error) {
	records, total, err := dao.NewRole().Paginate(ctx, dbquery.NewQuery(
		filter.Role{
			TitleLike: in.FilterTitleLike,
			State:     in.FilterState,
		},
		dbquery.WithSorts[filter.Role](in.Sort),
		dbquery.WithOffsetPage[filter.Role](in.Start, in.Limit),
	))
	if err != nil {
		return nil, 0, err
	}

	out := make([]*entity, 0, len(records))
	for _, r := range records {
		out = append(out, toEntity(r))
	}
	return out, total, nil
}

// Create 创建角色（标题唯一冲突经唯一索引+兜底判定 → 业务错误码；
// 保留名 super 拒绝新建）。
func (s *Service) Create(ctx context.Context, in *CreateRequest) (*entity, error) {
	if in.Title == core.RoleSuper {
		return nil, xerror.NewXCode(ecode.RoleSuperProtected)
	}
	record := &model.Role{
		Title:     in.Title,
		Remark:    in.Remark,
		State:     in.State,
		DataScope: in.DataScope,
	}
	if err := dao.NewRole().Create(ctx, record); err != nil {
		if isDuplicateEntry(err) {
			return nil, xerror.NewXCode(ecode.RoleTitleExists)
		}
		return nil, err
	}

	if err := core.InvalidatePermSet(ctx); err != nil {
		return nil, err
	}
	return toEntity(record), nil
}

// First 角色详情。
func (s *Service) First(ctx context.Context, id uint) (*entity, error) {
	record, err := dao.NewRole().First(ctx, id)
	if err != nil {
		return nil, err
	}
	return toEntity(record), nil
}

// Modify 修改角色（标题改判唯一冲突；保留名 super 只放行备注与数据范围
// 类字段——改标题或停用均拒绝）。
func (s *Service) Modify(ctx context.Context, id uint, in *ModifyRequest) (*entity, error) {
	record, err := dao.NewRole().First(ctx, id)
	if err != nil {
		return nil, err
	}
	if record.Title == core.RoleSuper && (in.Title != core.RoleSuper || in.State == 0) {
		return nil, xerror.NewXCode(ecode.RoleSuperProtected)
	}

	record.Title = in.Title
	record.Remark = in.Remark
	record.State = in.State
	record.DataScope = in.DataScope
	if err := dao.NewRole().Save(ctx, record); err != nil {
		if isDuplicateEntry(err) {
			return nil, xerror.NewXCode(ecode.RoleTitleExists)
		}
		return nil, err
	}

	if err := core.InvalidatePermSet(ctx); err != nil {
		return nil, err
	}
	return toEntity(record), nil
}

// Delete 删除角色（软删；绑定与关联保留为悬挂软引用——绑定侧查询
// join roles 已过滤软删行，悬挂不参与授权）。
func (s *Service) Delete(ctx context.Context, id uint) error {
	record, err := dao.NewRole().First(ctx, id)
	if err != nil {
		return err
	}
	if record.Title == core.RoleSuper {
		return xerror.NewXCode(ecode.RoleSuperProtected)
	}
	if _, err := dao.NewRole().Delete(ctx, id); err != nil {
		return err
	}
	return core.InvalidatePermSet(ctx)
}

// Authorization 角色授权快照（菜单 id 集 + 权限点 id 集，各升序；授权界面回显）。
func (s *Service) Authorization(ctx context.Context, roleID uint) (*AuthorizationSnapshot, error) {
	if _, err := dao.NewRole().First(ctx, roleID); err != nil {
		return nil, err
	}
	snapshot, err := dao.NewRoleAuthorization().AuthorizationOfRole(ctx, roleID)
	if err != nil {
		return nil, err
	}
	return &AuthorizationSnapshot{MenuIDs: snapshot.MenuIDs, PermissionIDs: snapshot.PermissionIDs}, nil
}

// ReplaceAuthorization 角色授权全量替换（菜单绑定与权限点绑定 dao 单事务双写；
// 缓存失效挂尾）。授权守卫在事务内判定为准；进入事务前先做一遍非事务预检
// （角色存在 → 保留角色 → 授予范围），同样的规则序、不进事务即拒——菜单/
// 权限点存在性与入口点不变量由事务内守卫判定（dao 复查为准）。
func (s *Service) ReplaceAuthorization(ctx context.Context, actorID, roleID uint, in *AuthorizationSnapshot) error {
	if err := precheckReplaceAuthorization(ctx, actorID, roleID, in); err != nil {
		return err
	}
	if err := dao.NewRoleAuthorization().ReplaceAuthorizationGuarded(ctx, actorID, roleID,
		in.MenuIDs, in.PermissionIDs, core.RoleSuper); err != nil {
		return err
	}
	return core.InvalidatePermSet(ctx)
}

// precheckReplaceAuthorization 非事务预检：与事务内守卫同一规则序（角色存在 →
// 保留角色 super 受保护 → 授予范围），让明显越界的请求不进事务即拒；角色
// 不存在按事务内同码论。结论不作为授权依据——预检与事务之间的状态变化由
// 事务内复判兜底；边界读出错的落向与事务内一致（只收紧不放开）。
func precheckReplaceAuthorization(ctx context.Context, actorID, roleID uint, in *AuthorizationSnapshot) error {
	record, err := dao.NewRole().First(ctx, roleID)
	if err != nil {
		if xerror.IsErrorCode(err, xcode.DBRecordNotFound.Code()) {
			return xerror.NewXCode(ecode.RolesNotFound)
		}
		return err
	}
	if record.Title == core.RoleSuper {
		return xerror.NewXCode(ecode.RoleSuperProtected)
	}
	bind := dao.NewRbacUserRole()
	actorSuper, err := bind.IsSuper(ctx, actorID, core.RoleSuper)
	if err != nil {
		actorSuper = false
	}
	if !actorSuper {
		held, err := bind.PermissionIDsOfUserHeld(ctx, actorID)
		if err != nil {
			held = nil
		}
		current, err := dao.NewRolePermission().PermissionIDsOfRole(ctx, roleID)
		if err != nil {
			return err
		}
		if _, hit := dao.FirstNotIn(dao.AddedIDs(current, in.PermissionIDs), held); hit {
			return xerror.NewXCode(ecode.AuthorizationExceedsActor)
		}
	}
	return nil
}

// beforeReplaceUserRolesTxHook 预检通过后、事务执行前的注入缝，仅测试设置
// （模拟预检与事务之间的状态变化）。生产代码不得设置。
var beforeReplaceUserRolesTxHook func()

// ReplaceUserRoles 用户-角色全量替换（dao 事务原子；缓存失效挂尾）。
// 授权守卫在事务内判定为准（启用角色+有效绑定口径，并发换绑经行锁串行化
// 后事务内重判）；进入事务前先做一遍非事务预检，同样的规则序、不进事务即拒。
func (s *Service) ReplaceUserRoles(ctx context.Context, actorID, userID uint, roleIDs []uint) error {
	if err := precheckReplaceUserRoles(ctx, actorID, userID, roleIDs); err != nil {
		return err
	}
	if beforeReplaceUserRolesTxHook != nil {
		beforeReplaceUserRolesTxHook()
	}
	if err := dao.NewRbacUserRole().ReplaceUserRoles(ctx, actorID, userID, roleIDs, core.RoleSuper); err != nil {
		return err
	}
	return core.InvalidatePermSet(ctx)
}

// precheckReplaceUserRoles 非事务预检：与事务内守卫同一规则序（最后持有人 →
// 授 super 资格 → 自摘 super → 授予范围），让明显越界的请求不进事务即拒。
// 结论不作为授权依据——预检与事务之间的状态变化由事务内复判兜底；边界读
// 出错的落向与事务内一致（只收紧不放开）。
func precheckReplaceUserRoles(ctx context.Context, actorID, userID uint, roleIDs []uint) error {
	bind := dao.NewRbacUserRole()
	superID := uint(0)
	super, err := dao.NewRole().FirstByTitle(ctx, core.RoleSuper)
	if err == nil {
		superID = super.ID
		// 最后持有人守卫（事务内同序先行）：读失败则跳过，交事务内锁定读判定
		if super.State == 1 {
			holders, herr := bind.UserIDsOfRole(ctx, superID)
			if herr == nil && isSoleHolder(holders, userID) && !containsID(roleIDs, superID) {
				return xerror.NewXCode(ecode.SuperHolderProtected)
			}
		}
	} else if !xerror.IsErrorCode(err, xcode.DBRecordNotFound.Code()) {
		return err
	}

	actorSuper, err := bind.IsSuper(ctx, actorID, core.RoleSuper)
	if err != nil {
		actorSuper = false
	}
	targetHasSuper, err := bind.IsSuper(ctx, userID, core.RoleSuper)
	if err != nil {
		targetHasSuper = true
	}
	grantSuper := superID > 0 && containsID(roleIDs, superID)
	if (grantSuper || targetHasSuper) && !actorSuper {
		return xerror.NewXCode(ecode.RoleSuperPrivilegeRequired)
	}
	if actorID == userID && targetHasSuper && !grantSuper {
		return xerror.NewXCode(ecode.RoleSelfSuperRevokeDenied)
	}
	if !actorSuper {
		held, err := bind.RolesOfUserHeld(ctx, actorID)
		if err != nil {
			held = nil
		}
		current, err := bind.RoleIDsOfUser(ctx, userID)
		if err != nil {
			return err
		}
		if _, hit := dao.FirstNotIn(dao.AddedIDs(current, roleIDs), held); hit {
			return xerror.NewXCode(ecode.RoleGrantExceedsActor)
		}
	}
	return nil
}

// isSoleHolder 用户是否为持有者集合中的唯一一位。
func isSoleHolder(holders []uint, userID uint) bool {
	return len(holders) == 1 && holders[0] == userID
}

// containsID id 集合包含判定。
func containsID(ids []uint, id uint) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

// Profile 当前登录者的角色与权限集（前端路由判定数据源）。
func (s *Service) Profile(ctx context.Context, userID uint) (*ProfileEntity, error) {
	roles, err := dao.NewRole().RolesOfUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	perms, err := core.PermSetOf(ctx, userID)
	if err != nil {
		return nil, err
	}

	p := &ProfileEntity{Roles: make([]*roleBrief, 0, len(roles)), Permissions: make([]*permBrief, 0, len(perms))}
	for i := range roles {
		if roles[i].Title == core.RoleSuper {
			p.IsSuper = true
		}
		p.Roles = append(p.Roles, toRoleBrief(&roles[i]))
	}
	for i := range perms {
		p.Permissions = append(p.Permissions, toPermBrief(&perms[i]))
	}
	return p, nil
}

// toEntity model → entity。
func toEntity(r *model.Role) *entity {
	return &entity{
		ID:          r.ID,
		CreatedTime: r.CreatedAt.Format("2006-01-02 15:04:05"),
		UpdatedTime: r.UpdatedAt.Format("2006-01-02 15:04:05"),
		Title:       r.Title,
		Remark:      r.Remark,
		State:       r.State,
		DataScope:   uint8(r.DataScope),
	}
}

func toRoleBrief(r *model.Role) *roleBrief {
	return &roleBrief{
		ID:          r.ID,
		CreatedTime: r.CreatedAt.Format("2006-01-02 15:04:05"),
		UpdatedTime: r.UpdatedAt.Format("2006-01-02 15:04:05"),
		Title:       r.Title,
		State:       r.State,
	}
}

func toPermBrief(p *model.Permission) *permBrief {
	return &permBrief{
		ID:          p.ID,
		CreatedTime: p.CreatedAt.Format("2006-01-02 15:04:05"),
		UpdatedTime: p.UpdatedAt.Format("2006-01-02 15:04:05"),
		Type:        uint8(p.Type),
		Title:       p.Title,
		Method:      p.Method,
		Path:        p.Path,
	}
}

// isDuplicateEntry 唯一索引冲突（底层驱动差异——按错误文本宽松判定，
// 冲突兜底语义：标题唯一索引兜底并发窗口）。
func isDuplicateEntry(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "Duplicate entry") || strings.Contains(msg, "UNIQUE constraint failed")
}
