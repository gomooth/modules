package departments

import (
	"context"

	"github.com/gomooth/xerror"

	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
)

// Service 部门管理能力包（树 CRUD+用户-部门绑定+角色 scope 设置）。
// **数据权限自举范本**（Tree 按当前用户 ScopeContext 过滤
// ——service 层显式取 scope、树按可见集合裁剪，克隆者照抄此范式接入
// 业务资源（不做全局拦截）。
type Service struct{}

// Tree 部门树（**scope 过滤自举**：super/全部=全树；本部门/及下级=绑定
// 及子树；自定义=集合并祖先链补齐（链路补齐仅为树渲染连续，节点可见
// 仍按集合）；空集=空树——不回退全量）。
func (s *Service) Tree(ctx context.Context, userID uint) ([]DeptNode, error) {
	sc, err := core.ScopeOf(ctx, userID)
	if err != nil {
		return nil, err
	}

	depts, err := dao.NewDepartment().All(ctx)
	if err != nil {
		return nil, err
	}

	if sc.Unrestricted() {
		return toDeptTree(core.BuildDeptTree(depts)), nil
	}

	visible := toDeptTree(core.BuildVisibleTree(depts, sc.DeptIDs))
	return visible, nil
}

// Create 创建部门。
func (s *Service) Create(ctx context.Context, in *CreateRequest) (*entity, error) {
	record := &model.Department{ParentID: in.ParentID, Title: in.Title, Sort: in.Sort, State: in.State}
	if err := dao.NewDepartment().Create(ctx, record); err != nil {
		return nil, err
	}
	if err := core.InvalidatePermSet(ctx); err != nil {
		return nil, err
	}
	return toEntity(record), nil
}

// First 部门详情。
func (s *Service) First(ctx context.Context, id uint) (*entity, error) {
	record, err := dao.NewDepartment().First(ctx, id)
	if err != nil {
		return nil, err
	}
	return toEntity(record), nil
}

// Modify 修改部门。
func (s *Service) Modify(ctx context.Context, id uint, in *ModifyRequest) (*entity, error) {
	record, err := dao.NewDepartment().First(ctx, id)
	if err != nil {
		return nil, err
	}
	record.ParentID = in.ParentID
	record.Title = in.Title
	record.Sort = in.Sort
	record.State = in.State
	if err := dao.NewDepartment().Save(ctx, record); err != nil {
		return nil, err
	}
	if err := core.InvalidatePermSet(ctx); err != nil {
		return nil, err
	}
	return toEntity(record), nil
}

// Delete 删除部门（**需无子部门**——防御性校验：有子级拒绝；绑定悬挂
// 由 join 过滤兜底）。
func (s *Service) Delete(ctx context.Context, id uint) error {
	hasChildren, err := dao.NewDepartment().HasChildren(ctx, id)
	if err != nil {
		return err
	}
	if hasChildren {
		return xerror.NewXCode(ecode.DeptHasChildren)
	}
	if _, err := dao.NewDepartment().Delete(ctx, id); err != nil {
		return err
	}
	return core.InvalidatePermSet(ctx)
}

// ReplaceUserDepartments 用户-部门绑定全量替换（dao 事务原子；缓存失效挂尾）。
func (s *Service) ReplaceUserDepartments(ctx context.Context, userID uint, items []UserDepartmentItem) error {
	rows := make([]*model.UserDepartment, 0, len(items))
	for _, it := range items {
		rows = append(rows, &model.UserDepartment{UserID: userID, DepartmentID: it.DepartmentID, IsPrimary: it.IsPrimary})
	}
	if err := dao.NewUserDepartment().ReplaceUserDepartments(ctx, userID, rows); err != nil {
		return err
	}
	return core.InvalidatePermSet(ctx)
}

// SetRoleScope 角色数据权限设置（dao 事务原子；缓存失效挂尾）。
func (s *Service) SetRoleScope(ctx context.Context, roleID uint, in *RoleScopeRequest) error {
	scope, err := attr.ParseDataScope(in.DataScope)
	if err != nil {
		return xerror.NewXCode(ecode.DeptScopeInvalid)
	}
	if err := dao.NewRole().SetScope(ctx, roleID, scope, in.DepartmentIDs); err != nil {
		return err
	}
	return core.InvalidatePermSet(ctx)
}

// toDeptTree core 节点→域节点（响应形态隔离）。
func toDeptTree(nodes []core.DeptNode) []DeptNode {
	out := make([]DeptNode, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, DeptNode{
			ID: n.ID, ParentID: n.ParentID, Title: n.Title, Sort: n.Sort,
			Children: toDeptTree(n.Children),
		})
	}
	return out
}

func toEntity(d *model.Department) *entity {
	return &entity{
		ID:       d.ID,
		ParentID: d.ParentID, Title: d.Title, Sort: d.Sort, State: d.State,
	}
}

// uniqueIDs 去重保序。
func uniqueIDs(ids []uint) []uint {
	seen := make(map[uint]struct{}, len(ids))
	out := make([]uint, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
