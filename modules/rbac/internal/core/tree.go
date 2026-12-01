package core

import (
	"server-api/modules/rbac/internal/model"
)

// DeptNode 部门树节点（facade 出口与树形响应复用）。
type DeptNode struct {
	ID       uint       `json:"id"`
	ParentID uint       `json:"parentId"`
	Title    string     `json:"title"`
	Sort     int        `json:"sort"`
	Children []DeptNode `json:"children"`
}

// BuildDeptTree 部门邻接表→树（全量节点；防环：环节点剔除不 panic——
// visited 集拦截自引用与回路）。
func BuildDeptTree(depts []model.Department) []DeptNode {
	children := make(map[uint][]model.Department)
	ids := make(map[uint]struct{}, len(depts))
	for _, d := range depts {
		ids[d.ID] = struct{}{}
		children[d.ParentID] = append(children[d.ParentID], d)
	}

	var build func(parentID uint, visiting map[uint]bool) []DeptNode
	build = func(parentID uint, visiting map[uint]bool) []DeptNode {
		nodes := make([]DeptNode, 0, len(children[parentID]))
		for _, d := range children[parentID] {
			if _, seen := visiting[d.ID]; seen {
				continue // 环：剔除该节点（防死循环）
			}
			visiting[d.ID] = true
			// 父不在节点集（悬挂 parent）：仍按根挂出（数据自洽性兜底）
			node := DeptNode{ID: d.ID, ParentID: d.ParentID, Title: d.Title, Sort: d.Sort}
			node.Children = build(d.ID, visiting)
			nodes = append(nodes, node)
			delete(visiting, d.ID)
		}
		return nodes
	}

	// 根集合=parent 不在集内的节点（parent=0 或悬挂 parent 均按根挂出）
	out := make([]DeptNode, 0)
	visiting := map[uint]bool{}
	for _, d := range depts {
		if _, ok := ids[d.ParentID]; ok {
			continue
		}
		if _, seen := visiting[d.ID]; seen {
			continue
		}
		visiting[d.ID] = true
		node := DeptNode{ID: d.ID, ParentID: d.ParentID, Title: d.Title, Sort: d.Sort}
		node.Children = build(d.ID, visiting)
		out = append(out, node)
		delete(visiting, d.ID)
	}
	return out
}

// DescendantIDs 指定部门的全部子孙 id（不含自身；「本部门及下级」scope 用）。
func DescendantIDs(depts []model.Department, rootID uint) []uint {
	children := make(map[uint][]uint, len(depts))
	for _, d := range depts {
		children[d.ParentID] = append(children[d.ParentID], d.ID)
	}

	out := make([]uint, 0)
	queue := append([]uint{}, children[rootID]...)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		out = append(out, id)
		queue = append(queue, children[id]...)
	}
	return out
}

// AncestorChain 节点的祖先 id 链（不含自身；自定义 scope 集的树渲染
// 补齐用）。
func AncestorChain(depts []model.Department, id uint) []uint {
	byID := make(map[uint]model.Department, len(depts))
	for _, d := range depts {
		byID[d.ID] = d
	}
	out := make([]uint, 0)
	visiting := map[uint]bool{id: true}
	cur, ok := byID[id]
	for ok && cur.ParentID != 0 {
		if _, seen := visiting[cur.ParentID]; seen {
			break // 环防御
		}
		out = append(out, cur.ParentID)
		visiting[cur.ParentID] = true
		cur, ok = byID[cur.ParentID]
	}
	return out
}

// BuildVisibleTree 可见部门集合（含祖先链补齐）→ 树（scope 过滤的树形态
// 出口：自定义集等策略消费——集合外的兄弟节点不可见，链路补齐仅为树渲染
// 连续性，不构成越权）。
func BuildVisibleTree(depts []model.Department, visibleIDs []uint) []DeptNode {
	if len(visibleIDs) == 0 {
		return nil
	}
	set := make(map[uint]struct{}, len(visibleIDs))
	for _, id := range visibleIDs {
		set[id] = struct{}{}
	}
	// 祖先链补齐
	complete := make(map[uint]struct{}, len(set))
	for id := range set {
		complete[id] = struct{}{}
		for _, anc := range AncestorChain(depts, id) {
			complete[anc] = struct{}{}
		}
	}
	filtered := make([]model.Department, 0, len(complete))
	for _, d := range depts {
		if _, ok := complete[d.ID]; ok {
			filtered = append(filtered, d)
		}
	}
	return BuildDeptTree(filtered)
}
