package menus

import (
	"context"

	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
)

// Service 菜单管理能力包（树 CRUD+用户菜单树出口；角色-菜单绑定归角色授权
// 合并写入，见 roles 能力包）。
type Service struct{}

// Tree 菜单全树（管理面列表）：缺省启用树（全树缓存——版本号失效同权限集）；
// IncludeDisabled=true 含停用全树——不走缓存直查，父节点缺失的断链节点剔除
// 不挂出。
func (s *Service) Tree(ctx context.Context, in *TreeRequest) ([]MenuNode, error) {
	if in != nil && in.IncludeDisabled {
		menus, err := dao.NewMenu().AllIncludeDisabled(ctx)
		if err != nil {
			return nil, err
		}
		return buildMenuTree(dropBrokenChains(menus)), nil
	}
	menus, err := core.AllMenusCached(ctx)
	if err != nil {
		return nil, err
	}
	return buildMenuTree(menus), nil
}

// Create 创建菜单（挂载点存在性守卫：parentId > 0 时父菜单须存在且未软删；
// 入口权限点存在性守卫：permissionId > 0 时权限点须存在且未软删——入口悬空的
// 页面在合并授权时因入口不变量不可授权，建入口处即拒绝）。
func (s *Service) Create(ctx context.Context, in *CreateRequest) (*MenuEntity, error) {
	if err := ensureParentExists(ctx, in.ParentID); err != nil {
		return nil, err
	}
	if err := ensureEntryPermissionExists(ctx, in.PermissionID); err != nil {
		return nil, err
	}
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
	entity := toEntity(record)
	// 事件只在落库成功后发出（写失败不发审计）
	emitAudit(ctx, objTypeMenu, record.ID, actionMenuCreate, nil, entity)
	return entity, nil
}

// First 菜单详情。
func (s *Service) First(ctx context.Context, id uint) (*MenuEntity, error) {
	record, err := dao.NewMenu().First(ctx, id)
	if err != nil {
		return nil, err
	}
	return toEntity(record), nil
}

// Modify 修改菜单（挂载点守卫：父缺失拒绝；移入自身或自身子树拒绝——成环使
// 子树脱离根集合；入口权限点存在性守卫同 Create）。
func (s *Service) Modify(ctx context.Context, id uint, in *ModifyRequest) (*MenuEntity, error) {
	record, err := dao.NewMenu().First(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := ensureParentNoCycle(ctx, id, in.ParentID); err != nil {
		return nil, err
	}
	if err := ensureEntryPermissionExists(ctx, in.PermissionID); err != nil {
		return nil, err
	}
	// 修改前快照读出即固化，供落库后的领域审计
	before := toEntity(record)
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
	entity := toEntity(record)
	emitAudit(ctx, objTypeMenu, id, actionMenuModify, before, entity)
	return entity, nil
}

// Delete 删除菜单（软删；有未删子节点拒绝——自上而下逐个删；绑定悬挂由
// join 过滤兜底——同 L1 绑定语义）。目标读出即固化删除前快照（供领域审计；
// 不存在的菜单按菜单不存在拒绝）。
func (s *Service) Delete(ctx context.Context, id uint) error {
	record, err := dao.NewMenu().First(ctx, id)
	if err != nil {
		return err
	}
	children, err := dao.NewMenu().CountChildren(ctx, id)
	if err != nil {
		return err
	}
	if children > 0 {
		return errMenuHasChildren
	}
	if _, err := dao.NewMenu().Delete(ctx, id); err != nil {
		return err
	}
	if err := core.InvalidatePermSet(ctx); err != nil {
		return err
	}
	// 事件只在软删成功后发出（删除失败不得落「已删除」审计）
	emitAudit(ctx, objTypeMenu, id, actionMenuDelete, toEntity(record), nil)
	return nil
}

// MenusOfUser 用户菜单树（profile 出口；super=全量启用菜单——含未分配，父
// 节点缺失的孤儿剪除；其余按角色授权过滤：启用全集上回溯补齐目录祖先、未
// 绑定非目录祖先断链、停用目录隐藏子树，返回前递归裁剪空目录）。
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

	if isSuper {
		menus, err := core.AllMenusCached(ctx)
		if err != nil {
			return nil, err
		}
		return buildMenuTree(dropBrokenChains(menus)), nil
	}

	// 非 super：启用全集为回溯底表（授权结果可能只有叶子——祖先目录补齐
	// 仅为树渲染连续性，不构成越权）
	universe, err := core.AllMenusCached(ctx)
	if err != nil {
		return nil, err
	}
	bound, err := core.MenusOfUserCached(ctx, userID)
	if err != nil {
		return nil, err
	}
	return buildMenuTree(trimEmptyDirs(backfillAncestors(universe, bound))), nil
}

// ensureParentExists 挂载点存在性守卫（新建）：parentId > 0 时父菜单须存在且未
// 软删（软删视同不存在）→ 菜单不存在；0=挂根，放行。悬挂父节点的菜单在启用树
// 里被断链剪枝整链剔除（子树不因父缺失被抬升为根）——建挂载点处即拒绝。
func ensureParentExists(ctx context.Context, parentID uint) error {
	if parentID == 0 {
		return nil
	}
	if _, err := dao.NewMenu().First(ctx, parentID); err != nil {
		if xerror.IsErrorCode(err, xcode.DBRecordNotFound.Code()) {
			return errMenuNotFound
		}
		return err
	}
	return nil
}

// ensureParentNoCycle 挂载点守卫（修改）：父不存在 → 菜单不存在；新父为自身或
// 祖先链上出现自身（自身后代）→ 拒绝成环。全量含停用为结构底表（停用菜单仍是
// 树结构成员），链回溯纯内存、无循环内查询。
func ensureParentNoCycle(ctx context.Context, id, parentID uint) error {
	if parentID == 0 {
		return nil
	}
	menus, err := dao.NewMenu().AllIncludeDisabled(ctx)
	if err != nil {
		return err
	}
	byID := make(map[uint]model.Menu, len(menus))
	for _, m := range menus {
		byID[m.ID] = m
	}
	cur, ok := byID[parentID]
	if !ok {
		return errMenuNotFound
	}
	visiting := map[uint]bool{id: true}
	for {
		if visiting[cur.ID] {
			return errMenuParentCycle
		}
		visiting[cur.ID] = true
		if cur.ParentID == 0 {
			return nil
		}
		next, ok := byID[cur.ParentID]
		if !ok {
			return nil // 悬挂祖先：链止，不成环
		}
		cur = next
	}
}

// ensureEntryPermissionExists 入口权限点存在性守卫：permissionId > 0 时权限点
// 须存在且未软删（软删视同不存在）；0=无入口，放行。入口悬空的页面在合并授权
// 时被入口不变量拒绝（入口权限点自身过不了存在性校验、进不了提交集），页面在
// 手工改入口前不可授权——建/改入口处即拒绝。
func ensureEntryPermissionExists(ctx context.Context, permissionID uint) error {
	if permissionID == 0 {
		return nil
	}
	if _, err := dao.NewPermission().First(ctx, permissionID); err != nil {
		if xerror.IsErrorCode(err, xcode.DBRecordNotFound.Code()) {
			return errPermissionNotFound
		}
		return err
	}
	return nil
}

// backfillAncestors 绑定集的祖先回溯（启用全集为底表）：
//   - 祖先目录补齐入集（目录未绑也可挂出——渲染连续性，非越权）；
//   - 链上未绑定的非目录祖先（页面/按钮）不穿透——整链丢弃，防借绑定叶子
//     外溢兄弟子树；
//   - 祖先不在启用全集（停用/已删/悬挂）——链止于绑定点（停用目录隐藏
//     子树，叶子不抬升为根）。
func backfillAncestors(universe, bound []model.Menu) []model.Menu {
	byID := make(map[uint]model.Menu, len(universe))
	for _, m := range universe {
		byID[m.ID] = m
	}
	boundIDs := make(map[uint]struct{}, len(bound))
	for _, m := range bound {
		boundIDs[m.ID] = struct{}{}
	}

	keep := make(map[uint]struct{}, len(bound))
	for _, m := range bound {
		if _, ok := keep[m.ID]; ok {
			continue // 多角色同绑定：join 重复行只回溯一次（链已入集）
		}
		chain, visible := visibleChain(m, byID, boundIDs)
		if !visible {
			continue
		}
		keep[m.ID] = struct{}{}
		for _, id := range chain {
			keep[id] = struct{}{}
		}
	}

	// 按全集原序过滤（保 sort asc, id asc 稳定序——兄弟排序随树构建）
	out := make([]model.Menu, 0, len(keep))
	for _, m := range universe {
		if _, ok := keep[m.ID]; ok {
			out = append(out, m)
		}
	}
	return out
}

// visibleChain 单个绑定节点的祖先链是否可挂出（可挂出时返回需补齐的祖先
// id 链，不含自身）。
func visibleChain(m model.Menu, byID map[uint]model.Menu, boundIDs map[uint]struct{}) ([]uint, bool) {
	chain := make([]uint, 0, 4)
	visiting := map[uint]bool{m.ID: true}
	cur := m
	for cur.ParentID != 0 {
		p, ok := byID[cur.ParentID]
		if !ok {
			return nil, false // 停用/已删/悬挂：链止于绑定点
		}
		if visiting[p.ID] {
			return nil, false // 环防御：脏数据不自洽时不死循环
		}
		visiting[p.ID] = true
		if _, isBound := boundIDs[p.ID]; !isBound && p.Type != attr.MenuTypeDirectory {
			return nil, false // 未绑定非目录祖先不穿透：整链丢弃
		}
		chain = append(chain, p.ID)
		cur = p
	}
	return chain, true
}

// dropBrokenChains 断链剪枝：父节点不在集合内的节点整链剔除（父停用不在
// 启用集/父已删/悬挂 id 同判）——子树不因父缺失被抬升为根；自环不成根、
// 环内节点互不可达，随剪枝出树。
func dropBrokenChains(menus []model.Menu) []model.Menu {
	byID := make(map[uint]struct{}, len(menus))
	for _, m := range menus {
		byID[m.ID] = struct{}{}
	}
	kept := make(map[uint]struct{}, len(menus))
	// 自根（parent=0）做可达性标记直至收敛（轮次=链长上界；悬挂/成环不参与）
	changed := true
	for changed {
		changed = false
		for _, m := range menus {
			if _, ok := kept[m.ID]; ok {
				continue
			}
			if m.ParentID == 0 {
				kept[m.ID] = struct{}{}
				changed = true
				continue
			}
			if m.ParentID != m.ID {
				if _, ok := kept[m.ParentID]; ok {
					kept[m.ID] = struct{}{}
					changed = true
				}
			}
		}
	}
	out := make([]model.Menu, 0, len(kept))
	for _, m := range menus {
		if _, ok := kept[m.ID]; ok {
			out = append(out, m)
		}
	}
	return out
}

// trimEmptyDirs 空目录递归裁剪（级联）：子目录剪空后父目录成空叶一并出树
// ——子树无启用页面的目录不挂空骨架；叶子（页面/按钮）不动。
func trimEmptyDirs(menus []model.Menu) []model.Menu {
	alive := make(map[uint]struct{}, len(menus))
	for _, m := range menus {
		alive[m.ID] = struct{}{}
	}
	// 逐轮剪空叶目录直至收敛（轮次=嵌套深度上界）
	changed := true
	for changed {
		changed = false
		hasChild := make(map[uint]bool, len(menus))
		for _, m := range menus {
			if _, ok := alive[m.ID]; !ok || m.ParentID == m.ID {
				continue
			}
			hasChild[m.ParentID] = true
		}
		for _, m := range menus {
			if m.Type != attr.MenuTypeDirectory {
				continue
			}
			if _, ok := alive[m.ID]; !ok {
				continue
			}
			if !hasChild[m.ID] {
				delete(alive, m.ID)
				changed = true
			}
		}
	}
	out := make([]model.Menu, 0, len(alive))
	for _, m := range menus {
		if _, ok := alive[m.ID]; ok {
			out = append(out, m)
		}
	}
	return out
}

// buildMenuTree 平铺→树（id 层指针挂载+递归物化：全量挂载完成后再自根取值
// ——逐值拷贝 append 会把深层子树滞留指针层，物化树丢孙节点）；悬挂 parent
// 按根挂出——启用全集数据源语义；join 重复行按首行去重；叶子 Children 为
// [] 非 null，兄弟按入参序（dao 层 sort asc, id asc）。
func buildMenuTree(menus []model.Menu) []MenuNode {
	byID := make(map[uint]*MenuNode, len(menus))
	order := make([]uint, 0, len(menus))
	for _, m := range menus {
		if _, dup := byID[m.ID]; dup {
			continue
		}
		byID[m.ID] = &MenuNode{
			ID: m.ID, ParentID: m.ParentID, Title: m.Title,
			Type: uint8(m.Type), Path: m.Path, PermissionID: m.PermissionID,
			Sort: m.Sort, Hidden: m.Hidden, State: m.State,
		}
		order = append(order, m.ID)
	}

	// 第一轮：子指针归父（挂载完成前不取值——深层子树在指针层就位）
	children := make(map[uint][]*MenuNode, len(byID))
	for _, id := range order {
		n := byID[id]
		if n.ParentID == id {
			continue // 自环不挂载（按根挂出）
		}
		if parent, ok := byID[n.ParentID]; ok {
			children[parent.ID] = append(children[parent.ID], n)
		}
	}

	// 第二轮：根收集 + 递归物化
	var materialize func(nodes []*MenuNode) []MenuNode
	materialize = func(nodes []*MenuNode) []MenuNode {
		out := make([]MenuNode, 0, len(nodes))
		for _, n := range nodes {
			node := *n
			node.Children = materialize(children[n.ID])
			out = append(out, node)
		}
		return out
	}
	roots := make([]*MenuNode, 0)
	for _, id := range order {
		n := byID[id]
		if _, ok := byID[n.ParentID]; !ok || n.ParentID == n.ID {
			roots = append(roots, n)
		}
	}
	return materialize(roots)
}

func toEntity(m *model.Menu) *MenuEntity {
	return &MenuEntity{
		ID:       m.ID,
		ParentID: m.ParentID, Title: m.Title, Type: uint8(m.Type), Path: m.Path,
		PermissionID: m.PermissionID, Sort: m.Sort, Hidden: m.Hidden, State: m.State,
	}
}
