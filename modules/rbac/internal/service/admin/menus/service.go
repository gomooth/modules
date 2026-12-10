package menus

import (
	"context"

	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
)

// Service 菜单管理能力包（树 CRUD+角色-菜单替换+用户菜单树出口）。
type Service struct{}

// Tree 启用菜单全树（管理面列表；全树缓存——版本号失效同权限集）。
func (s *Service) Tree(ctx context.Context) ([]MenuNode, error) {
	menus, err := core.AllMenusCached(ctx)
	if err != nil {
		return nil, err
	}
	return buildMenuTree(menus), nil
}

// Create 创建菜单。
func (s *Service) Create(ctx context.Context, in *CreateRequest) (*entity, error) {
	record := &model.Menu{
		ParentID:     in.ParentID,
		Title:        in.Title,
		Type:         attr.MenuType(in.Type),
		Path:         in.Path,
		PermissionID: in.PermissionID,
		Sort:         in.Sort,
		Hidden:       in.Hidden,
		State:        in.State,
	}
	if err := dao.NewMenu().Create(ctx, record); err != nil {
		return nil, err
	}
	if err := core.InvalidatePermSet(ctx); err != nil {
		return nil, err
	}
	return toEntity(record), nil
}

// First 菜单详情。
func (s *Service) First(ctx context.Context, id uint) (*entity, error) {
	record, err := dao.NewMenu().First(ctx, id)
	if err != nil {
		return nil, err
	}
	return toEntity(record), nil
}

// Modify 修改菜单。
func (s *Service) Modify(ctx context.Context, id uint, in *ModifyRequest) (*entity, error) {
	record, err := dao.NewMenu().First(ctx, id)
	if err != nil {
		return nil, err
	}
	record.ParentID = in.ParentID
	record.Title = in.Title
	record.Type = attr.MenuType(in.Type)
	record.Path = in.Path
	record.PermissionID = in.PermissionID
	record.Sort = in.Sort
	record.Hidden = in.Hidden
	record.State = in.State
	if err := dao.NewMenu().Save(ctx, record); err != nil {
		return nil, err
	}
	if err := core.InvalidatePermSet(ctx); err != nil {
		return nil, err
	}
	return toEntity(record), nil
}

// Delete 删除菜单（软删；绑定悬挂由 join 过滤兜底——同 L1 绑定语义）。
func (s *Service) Delete(ctx context.Context, id uint) error {
	if _, err := dao.NewMenu().Delete(ctx, id); err != nil {
		return err
	}
	return core.InvalidatePermSet(ctx)
}

// ReplaceRoleMenus 角色-菜单全量替换（dao 事务原子；缓存失效挂尾）。
func (s *Service) ReplaceRoleMenus(ctx context.Context, roleID uint, menuIDs []uint) error {
	if err := dao.NewRoleMenu().ReplaceRoleMenus(ctx, roleID, menuIDs); err != nil {
		return err
	}
	return core.InvalidatePermSet(ctx)
}

// MenusOfRole 角色当前菜单 id 集（替换界面回显）。
func (s *Service) MenusOfRole(ctx context.Context, roleID uint) ([]uint, error) {
	return dao.NewRoleMenu().MenuIDsOfRole(ctx, roleID)
}

// MenusOfUser 用户菜单树（profile 出口；super=全量启用菜单——含未分配；
// 其余按角色授权过滤）。
func (s *Service) MenusOfUser(ctx context.Context, userID uint) ([]MenuNode, error) {
	roles, err := core.RolesOfUserCached(ctx, userID)
	if err != nil {
		return nil, err
	}

	// super 判定纯内存扫描；数据查询在循环外（禁止循环内调 DAO——N+1）
	isSuper := false
	for _, r := range roles {
		if r.Title == core.RoleSuper {
			isSuper = true
			break
		}
	}

	var menus []model.Menu
	if isSuper {
		menus, err = core.AllMenusCached(ctx)
	} else {
		menus, err = core.MenusOfUserCached(ctx, userID)
	}
	if err != nil {
		return nil, err
	}
	return buildMenuTree(menus), nil
}

// buildMenuTree 平铺→树（父子归位；悬挂 parent 按根挂出——menu.All 语义
// 数据源为启用全集）。
func buildMenuTree(menus []model.Menu) []MenuNode {
	byID := make(map[uint]*MenuNode, len(menus))
	order := make([]uint, 0, len(menus))
	for i := range menus {
		n := &MenuNode{
			ID: menus[i].ID, ParentID: menus[i].ParentID, Title: menus[i].Title,
			Type: uint8(menus[i].Type), Path: menus[i].Path, PermissionID: menus[i].PermissionID,
			Sort: menus[i].Sort, Hidden: menus[i].Hidden,
		}
		byID[menus[i].ID] = n
		order = append(order, menus[i].ID)
	}

	// 第一轮：子归父（指针层 append）
	for _, id := range order {
		n := byID[id]
		if parent, ok := byID[n.ParentID]; ok && parent.ID != n.ID {
			parent.Children = append(parent.Children, *n)
		}
	}
	// 第二轮：收集根（全树 append 完成后取值——值拷贝含完整子树）
	roots := make([]MenuNode, 0)
	for _, id := range order {
		n := byID[id]
		if _, ok := byID[n.ParentID]; !ok || n.ParentID == n.ID {
			roots = append(roots, *n)
		}
	}
	return roots
}

func toEntity(m *model.Menu) *entity {
	return &entity{
		ID:       m.ID,
		ParentID: m.ParentID, Title: m.Title, Type: uint8(m.Type), Path: m.Path,
		PermissionID: m.PermissionID, Sort: m.Sort, Hidden: m.Hidden, State: m.State,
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
