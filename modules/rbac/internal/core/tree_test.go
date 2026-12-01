package core

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/modules/rbac/internal/model"
)

func sampleDepts() (depts []model.Department, byTitle map[string]uint) {
	// d1(总部) > d11(研发) > d111(后端组) + d12(市场)
	depts = []model.Department{
		{ID: 1, ParentID: 0, Title: "总部", Sort: 1, State: 1},
		{ID: 11, ParentID: 1, Title: "研发", Sort: 1, State: 1},
		{ID: 111, ParentID: 11, Title: "后端组", Sort: 1, State: 1},
		{ID: 12, ParentID: 1, Title: "市场", Sort: 2, State: 1},
	}
	byTitle = map[string]uint{}
	for _, d := range depts {
		byTitle[d.Title] = d.ID
	}
	return depts, byTitle
}

// TestBuildDeptTree 树构建：子级归位/根集合/子孙集/祖先链。
func TestBuildDeptTree(t *testing.T) {
	depts, byTitle := sampleDepts()

	tree := BuildDeptTree(depts)
	require.Len(t, tree, 1, "根=总部")
	root := tree[0]
	assert.Equal(t, "总部", root.Title)
	require.Len(t, root.Children, 2)
	assert.Equal(t, "研发", root.Children[0].Title)
	assert.Equal(t, "市场", root.Children[1].Title)
	require.Len(t, root.Children[0].Children, 1)
	assert.Equal(t, "后端组", root.Children[0].Children[0].Title)

	// 子孙集：研发 → 后端组
	desc := DescendantIDs(depts, byTitle["研发"])
	assert.Equal(t, []uint{byTitle["后端组"]}, desc)
	// 总部 → 研发+后端组+市场（广度序）
	desc = DescendantIDs(depts, byTitle["总部"])
	assert.Len(t, desc, 3)

	// 祖先链：后端组 → 研发+总部
	chain := AncestorChain(depts, byTitle["后端组"])
	assert.Equal(t, []uint{byTitle["研发"], byTitle["总部"]}, chain)
}

// TestBuildDeptTreeCycle 防环：自引用/回路不 panic、
// 环节点剔除。
func TestBuildDeptTreeCycle(t *testing.T) {
	// 自引用：后端组 parent=自己
	depts, _ := sampleDepts()
	depts[2].ParentID = 111
	assert.NotPanics(t, func() { BuildDeptTree(depts) })

	// 回路：总部 parent=后端组（1→11→111→1 环）
	depts, _ = sampleDepts()
	depts[0].ParentID = 111
	assert.NotPanics(t, func() {
		tree := BuildDeptTree(depts)
		_ = tree
	}, "全环数据不 panic（悬挂 parent 按根兜底+环剔除）")
}

// TestScopeVisibleTree 便捷：scope 可见集合→含祖先链补齐的树（自举范本消费
// 的纯函数位——语义：集合节点+祖先链，链路补齐不越权）。
func TestScopeVisibleTree(t *testing.T) {
	depts, byTitle := sampleDepts()

	// 自定义集={后端组}：树=总部>研发>后端组（祖先链补齐）
	tree := BuildVisibleTree(depts, []uint{byTitle["后端组"]})
	require.Len(t, tree, 1)
	assert.Equal(t, "总部", tree[0].Title)
	require.Len(t, tree[0].Children, 1)
	assert.Equal(t, "研发", tree[0].Children[0].Title)
	require.Len(t, tree[0].Children[0].Children, 1)
	assert.Equal(t, "后端组", tree[0].Children[0].Children[0].Title)

	// 空集=空树
	assert.Empty(t, BuildVisibleTree(depts, nil))
}
