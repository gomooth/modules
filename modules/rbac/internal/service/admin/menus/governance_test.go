package menus

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
)

// —— 树治理纯函数的边界用例与含停用视图、挂载点状态口径 ——

// menuIDs 菜单切片的 id 序列（保持入参序）。
func menuIDs(menus []model.Menu) []uint {
	ids := make([]uint, 0, len(menus))
	for _, m := range menus {
		ids = append(ids, m.ID)
	}
	return ids
}

// TestDropBrokenChainsDropsTwoCycle 断链剪枝的环处置：A→B→A 两节点互为父子、
// 都不以 parent=0 起步——环内节点互相「可达」却不可达根，整环出树；挂在环上的
// 子节点随环出树；自环节点同理。不因「父在集合内」被误当作可达。
func TestDropBrokenChainsDropsTwoCycle(t *testing.T) {
	a := model.Menu{ID: 1, ParentID: 2, Title: "A", Type: attr.MenuTypePage}
	b := model.Menu{ID: 2, ParentID: 1, Title: "B", Type: attr.MenuTypePage}
	hang := model.Menu{ID: 3, ParentID: 1, Title: "挂环节点", Type: attr.MenuTypePage}
	self := model.Menu{ID: 5, ParentID: 5, Title: "自环", Type: attr.MenuTypePage}
	root := model.Menu{ID: 4, ParentID: 0, Title: "根", Type: attr.MenuTypeDirectory}

	kept := dropBrokenChains([]model.Menu{a, b, hang, self, root})
	assert.Equal(t, []uint{4}, menuIDs(kept), "环、挂环节点与自环节点整链出树，根保留")
}

// TestTrimEmptyDirsCascadesMultiLevel 空目录级联裁剪：目录 → 空目录 → 无页面，
// 内层先剪空、外层随之成空叶一并出树（多级级联）；旁侧持有页面的目录不受
// 影响；页面叶子不动。
func TestTrimEmptyDirsCascadesMultiLevel(t *testing.T) {
	l1 := model.Menu{ID: 1, ParentID: 0, Title: "一级目录", Type: attr.MenuTypeDirectory}
	l2 := model.Menu{ID: 2, ParentID: 1, Title: "二级目录", Type: attr.MenuTypeDirectory}
	l3 := model.Menu{ID: 3, ParentID: 2, Title: "三级空目录", Type: attr.MenuTypeDirectory}
	keptDir := model.Menu{ID: 4, ParentID: 0, Title: "有页面目录", Type: attr.MenuTypeDirectory}
	page := model.Menu{ID: 5, ParentID: 4, Title: "页面", Type: attr.MenuTypePage}

	kept := trimEmptyDirs([]model.Menu{l1, l2, l3, keptDir, page})
	assert.Equal(t, []uint{4, 5}, menuIDs(kept), "三级空目录链一并出树；有页面的目录与页面保留")
}

// TestTrimEmptyDirsKeepsDirWithOnlyButtons 目录子树只剩按钮时目录保留：裁剪
// 只剪「无任何存活子节点」的目录（空骨架），按钮是叶子、与页面同样不动——
// 按钮所挂的目录不是空骨架（已定决策：裁剪口径是「目录是否还有子节点」，
// 不是「子树是否有页面」）。多级同理：按钮上溯的目录链全部保留。
func TestTrimEmptyDirsKeepsDirWithOnlyButtons(t *testing.T) {
	outer := model.Menu{ID: 1, ParentID: 0, Title: "外层目录", Type: attr.MenuTypeDirectory}
	inner := model.Menu{ID: 2, ParentID: 1, Title: "内层目录", Type: attr.MenuTypeDirectory}
	btn := model.Menu{ID: 3, ParentID: 2, Title: "按钮", Type: attr.MenuTypeButton}

	kept := trimEmptyDirs([]model.Menu{outer, inner, btn})
	assert.Equal(t, []uint{1, 2, 3}, menuIDs(kept), "按钮上溯的目录链全部保留")
}

// TestMenuTreeIncludeDisabledDropsChildrenOfSoftDeletedParent 含停用视图遇软删
// 父节点：父行已软删（含停用全集按软删视同不存在，不含该行）时子节点父缺失，
// 断链剪枝整链剔除——子节点不抬升为根（含停用视图是结构视图，断链不挂出）。
func TestMenuTreeIncludeDisabledDropsChildrenOfSoftDeletedParent(t *testing.T) {
	rootID, childID := seedMenuCycleGuard(t)
	ctx := context.Background()
	_, err := dao.NewMenu().Delete(ctx, rootID)
	require.NoError(t, err)
	require.NoError(t, core.InvalidatePermSet(ctx))
	svc := new(Service)

	full, err := svc.Tree(ctx, &TreeRequest{IncludeDisabled: true})
	require.NoError(t, err)
	assert.Nil(t, findMenuNode(full, rootID), "软删父节点不在含停用全集")
	assert.Nil(t, findMenuNode(full, childID), "软删父下的子节点断链剔除，不抬升为根")
}

// TestMenuCreateUnderDisabledParentAccepted 新建菜单的挂载点守卫只看存在性：
// 父节点停用（state=0）仍存在，子节点照常可挂——停用≠不存在。含停用视图里子树
// 完整挂在停用父下；用户菜单树以启用全集回溯祖先，停用父不在全集、子树随父
// 隐藏（见 backfillAncestors），父重新启用即整棵恢复，不须逐个补挂。
func TestMenuCreateUnderDisabledParentAccepted(t *testing.T) {
	rootID, _ := seedMenuCycleGuard(t)
	ctx := context.Background()
	svc := new(Service)
	_, err := svc.Modify(ctx, rootID, &ModifyRequest{CreateRequest{
		Title: "守卫根目录", Type: uint8(attr.MenuTypeDirectory), Sort: 1, State: 0,
	}})
	require.NoError(t, err, "前置：父节点停用")

	created, err := svc.Create(ctx, &CreateRequest{
		ParentID: rootID, Title: "停用父下新节点", Type: uint8(attr.MenuTypePage),
		Path: "/gov-under-disabled", State: 1,
	})
	require.NoError(t, err, "parentId 指向停用父节点应放行（停用≠不存在）")
	assert.Equal(t, rootID, created.ParentID)

	// 含停用视图：新节点挂在停用父下，父子关系落库即所见
	full, err := svc.Tree(ctx, &TreeRequest{IncludeDisabled: true})
	require.NoError(t, err)
	parent := findMenuNode(full, rootID)
	require.NotNil(t, parent, "停用父节点在含停用视图")
	assert.NotNil(t, findMenuNode(parent.Children, created.ID), "新节点挂在停用父下（含停用视图完整可见）")
}
