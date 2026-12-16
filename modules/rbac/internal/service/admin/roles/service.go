package roles

import (
	"context"
	"sort"

	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/xerror"

	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/filter"
	"server-api/modules/rbac/internal/model"
)

// Service 角色管理能力包（面适配服务，只被 adminapi import；覆盖角色
// CRUD、角色授权（菜单+权限点）合并读写、用户-角色全量替换、用户直授权限、
// profile 出口——管理面紧凑单域）。
type Service struct{}

// Paginate 角色分页列表。
func (s *Service) Paginate(ctx context.Context, in *PaginateRequest) ([]*RoleEntity, uint, error) {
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

	out := make([]*RoleEntity, 0, len(records))
	for _, r := range records {
		out = append(out, toEntity(r))
	}
	return out, total, nil
}

// Create 创建角色（标题唯一冲突经唯一索引+兜底判定 → 业务错误码；
// 保留名 super 拒绝新建）。
func (s *Service) Create(ctx context.Context, in *CreateRequest) (*RoleEntity, error) {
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
	entity := toEntity(record)
	// 事件只在落库成功后发出（写失败不发审计）
	emitAudit(ctx, objTypeRole, record.ID, actionRoleCreate, nil, entity)
	return entity, nil
}

// First 角色详情。
func (s *Service) First(ctx context.Context, id uint) (*RoleEntity, error) {
	record, err := dao.NewRole().First(ctx, id)
	if err != nil {
		return nil, err
	}
	return toEntity(record), nil
}

// Modify 修改角色（标题改判唯一冲突；保留名 super 只放行备注与数据范围
// 类字段——改标题或停用均拒绝）。
func (s *Service) Modify(ctx context.Context, id uint, in *ModifyRequest) (*RoleEntity, error) {
	record, err := dao.NewRole().First(ctx, id)
	if err != nil {
		return nil, err
	}
	if record.Title == core.RoleSuper && (in.Title != core.RoleSuper || in.State == 0) {
		return nil, xerror.NewXCode(ecode.RoleSuperProtected)
	}

	// 修改前快照读出即固化，供落库后的领域审计
	before := toEntity(record)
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
	entity := toEntity(record)
	emitAudit(ctx, objTypeRole, id, actionRoleModify, before, entity)
	return entity, nil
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
	if err := core.InvalidatePermSet(ctx); err != nil {
		return err
	}
	// 事件只在软删成功后发出（删除失败不得落「已删除」审计）
	emitAudit(ctx, objTypeRole, id, actionRoleDelete, toEntity(record), nil)
	return nil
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
// 缓存失效挂尾）。授权判定在事务内为准；进入事务前先经 dao 非事务预检——与
// 事务内守卫出自同一判定函数、同一规则序（不加行锁），不进事务即拒；预检
// 结论不作为授权依据，预检与事务之间的状态变化由事务内复判兜底。
func (s *Service) ReplaceAuthorization(ctx context.Context, actorID, roleID uint, in *AuthorizationSnapshot) error {
	if err := dao.NewRoleAuthorization().PrecheckReplaceAuthorization(ctx, actorID, roleID,
		in.MenuIDs, in.PermissionIDs, core.RoleSuper); err != nil {
		return err
	}
	// 审计 before 快照 = 替换前授权现状（注入缝之前读——快照对位预检所见现状；
	// 读失败按未知记录，见 authorizationSnapshot）
	before := authorizationSnapshot(ctx, roleID)
	if beforeReplaceAuthorizationTxHook != nil {
		beforeReplaceAuthorizationTxHook()
	}
	if err := dao.NewRoleAuthorization().ReplaceAuthorizationGuarded(ctx, actorID, roleID,
		in.MenuIDs, in.PermissionIDs, core.RoleSuper); err != nil {
		return err
	}
	if err := core.InvalidatePermSet(ctx); err != nil {
		return err
	}
	// 审计 after 快照 = 替换后实际授权现状（dao 按请求集全量落库，回读取权威口径）
	emitAudit(ctx, objTypeRole, roleID, actionRoleReplaceAuthorization,
		before, authorizationSnapshot(ctx, roleID))
	return nil
}

// beforeReplaceAuthorizationTxHook 预检通过后、事务执行前的注入缝，仅测试设置
// （模拟预检与事务之间的状态变化）。生产代码不得设置。
var beforeReplaceAuthorizationTxHook func()

// ReplaceUserRoles 用户-角色全量替换（dao 事务原子；缓存失效挂尾）。
// 授权判定在事务内为准（启用角色+有效绑定口径，并发换绑经行锁串行化后事务
// 内重判）；进入事务前先经 dao 非事务预检——与事务内守卫出自同一判定函数、
// 同一规则序（不加行锁），不进事务即拒；预检结论不作为授权依据。
func (s *Service) ReplaceUserRoles(ctx context.Context, actorID, userID uint, roleIDs []uint) error {
	if err := dao.NewRbacUserRole().PrecheckReplaceUserRoles(ctx, actorID, userID, roleIDs, core.RoleSuper); err != nil {
		return err
	}
	// 审计 before 快照 = 替换前实际绑定集（注入缝之前读——快照对位预检所见现状；
	// 读失败按未知记录，见 userRolesSnapshot）
	before := userRolesSnapshot(ctx, userID)
	if beforeReplaceUserRolesTxHook != nil {
		beforeReplaceUserRolesTxHook()
	}
	if err := dao.NewRbacUserRole().ReplaceUserRoles(ctx, actorID, userID, roleIDs, core.RoleSuper); err != nil {
		return err
	}
	if err := core.InvalidatePermSet(ctx); err != nil {
		return err
	}
	// 对象是被调整角色集的用户（object_type=user，object_id=目标用户 id）
	emitAudit(ctx, objTypeUser, userID, actionRoleReplaceUserRoles,
		before, userRolesSnapshot(ctx, userID))
	return nil
}

// beforeReplaceUserRolesTxHook 预检通过后、事务执行前的注入缝，仅测试设置
// （模拟预检与事务之间的状态变化）。生产代码不得设置。
var beforeReplaceUserRolesTxHook func()

// UserPermissions 用户直授权限点列表（仅直授集，不含经角色路径获得的权限点；
// 按权限点 id 升序，空集为空数组）。指向已软删权限点的直授不计入。
func (s *Service) UserPermissions(ctx context.Context, userID uint) ([]PermBrief, error) {
	ids, err := dao.NewRbacUserPermission().PermissionIDsOfUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]PermBrief, 0, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	perms, err := dao.NewPermission().ListByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[uint]PermBrief, len(perms))
	for i := range perms {
		byID[perms[i].ID] = toPermBrief(&perms[i])
	}
	for _, id := range ids {
		if p, ok := byID[id]; ok {
			out = append(out, p)
		}
	}
	return out, nil
}

// ReplaceUserPermissions 用户直授权限全量替换（dao 事务原子；缓存失效挂尾）。
// 授权判定在事务内为准；进入事务前先经 dao 非事务预检——与事务内守卫出自
// 同一判定函数、同一规则序（不加行锁），不进事务即拒；预检结论不作为授权
// 依据。
func (s *Service) ReplaceUserPermissions(ctx context.Context, actorID, userID uint, permissionIDs []uint) error {
	if err := dao.NewRbacUserPermission().PrecheckReplaceUserPermissions(ctx, actorID, userID,
		permissionIDs, core.RoleSuper); err != nil {
		return err
	}
	// 审计 before 快照 = 替换前实际直授集（注入缝之前读——快照对位预检所见现状；
	// 读失败按未知记录，见 userPermissionsSnapshot）
	before := userPermissionsSnapshot(ctx, userID)
	if beforeReplaceUserPermissionsTxHook != nil {
		beforeReplaceUserPermissionsTxHook()
	}
	if err := dao.NewRbacUserPermission().ReplaceUserPermissionsGuarded(ctx, actorID, userID,
		permissionIDs, core.RoleSuper); err != nil {
		return err
	}
	if err := core.InvalidatePermSet(ctx); err != nil {
		return err
	}
	// 对象是被调整直授集的用户（object_type=user，object_id=目标用户 id）
	emitAudit(ctx, objTypeUser, userID, actionRoleReplaceUserPermissions,
		before, userPermissionsSnapshot(ctx, userID))
	return nil
}

// beforeReplaceUserPermissionsTxHook 预检通过后、事务执行前的注入缝，仅测试设置
// （验证预检拒绝不进事务 / 模拟预检与事务之间的状态变化）。生产代码不得设置。
var beforeReplaceUserPermissionsTxHook func()

// UserRolesItem 用户角色批量查询条目（无角色用户为空角色条目——空数组非 null）。
type UserRolesItem struct {
	UserID uint        `json:"userId"`
	Roles  []RoleBrief `json:"roles"`
}

// RolesOfUsers 批量查询用户角色（条目按 userId 升序返回；软删与停用角色
// 不计入；无角色用户返回空角色条目）。
func (s *Service) RolesOfUsers(ctx context.Context, userIDs []uint) ([]UserRolesItem, error) {
	rolesByUser, err := dao.NewRole().RolesOfUsers(ctx, userIDs)
	if err != nil {
		return nil, err
	}

	ordered := make([]uint, len(userIDs))
	copy(ordered, userIDs)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i] < ordered[j] })

	out := make([]UserRolesItem, 0, len(ordered))
	for _, id := range ordered {
		roles := rolesByUser[id]
		item := UserRolesItem{UserID: id, Roles: make([]RoleBrief, 0, len(roles))}
		for i := range roles {
			item.Roles = append(item.Roles, toRoleBrief(&roles[i]))
		}
		out = append(out, item)
	}
	return out, nil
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

	p := &ProfileEntity{Roles: make([]RoleBrief, 0, len(roles)), Permissions: make([]PermBrief, 0, len(perms))}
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

// toEntity model → RoleEntity。
func toEntity(r *model.Role) *RoleEntity {
	return &RoleEntity{
		ID:          r.ID,
		CreatedTime: r.CreatedAt.Format("2006-01-02 15:04:05"),
		UpdatedTime: r.UpdatedAt.Format("2006-01-02 15:04:05"),
		Title:       r.Title,
		Remark:      r.Remark,
		State:       r.State,
		DataScope:   uint8(r.DataScope),
	}
}

func toRoleBrief(r *model.Role) RoleBrief {
	return RoleBrief{
		ID:          r.ID,
		CreatedTime: r.CreatedAt.Format("2006-01-02 15:04:05"),
		UpdatedTime: r.UpdatedAt.Format("2006-01-02 15:04:05"),
		Title:       r.Title,
		State:       r.State,
	}
}

func toPermBrief(p *model.Permission) PermBrief {
	return PermBrief{
		ID:          p.ID,
		CreatedTime: p.CreatedAt.Format("2006-01-02 15:04:05"),
		UpdatedTime: p.UpdatedAt.Format("2006-01-02 15:04:05"),
		Type:        uint8(p.Type),
		Title:       p.Title,
		Method:      p.Method,
		Path:        p.Path,
	}
}

// isDuplicateEntry 唯一索引冲突兜底判定（跨方言文案归一在 dao.IsUniqueViolation
// ——标题唯一索引兜底并发窗口）。
func isDuplicateEntry(err error) bool {
	return dao.IsUniqueViolation(err)
}
