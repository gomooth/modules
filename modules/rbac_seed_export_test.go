package modules_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/modules/rbac"
)

// 宿主默认数据种子的根包可达性守护：宿主位于 modules/rbac 树外，只 import
// 根包即须能实现 DefaultSeed 并登记——MenuSeed/RoleSeed 与菜单类型、数据
// 范围常量都须以根包形态导出（model/attr 属模块私有 internal，宿主 import
// 不到；树内测试天然能 import internal，测不出这类缺口）。本文件除 testify
// 外只 import rbac 根包：编译通过即导出面完整；用例逐一引用全部导出名并
// 钉住取值（菜单类型与数据范围落库，宿主数据面依赖数值稳定）。
type hostSeed struct{}

// 编译期闭环：宿主实现满足根包接口。
var _ rbac.DefaultSeed = hostSeed{}

func (hostSeed) MenuTree() []rbac.MenuSeed {
	return []rbac.MenuSeed{{
		Title: "宿主目录",
		Type:  rbac.MenuTypeDirectory,
		Children: []rbac.MenuSeed{{
			Title:      "宿主页面",
			Type:       rbac.MenuTypePage,
			Permission: "GET /host/pages",
			Children: []rbac.MenuSeed{{
				Title: "宿主按钮",
				Type:  rbac.MenuTypeButton,
			}},
		}},
	}}
}

func (hostSeed) RoleSeeds() []rbac.RoleSeed {
	return []rbac.RoleSeed{
		{Title: "host-all", DataScope: rbac.DataScopeAll, Menus: []string{"/host/pages"}},
		{Title: "host-dept", DataScope: rbac.DataScopeSelfDept},
		{Title: "host-dept-children", DataScope: rbac.DataScopeSelfDeptAndChildren},
		{Title: "host-custom", DataScope: rbac.DataScopeCustom},
	}
}

// TestHostRegistersDefaultSeedViaRootPackageOnly 宿主实现经根包登记后，种子
// 数据以根包常量原样回读、取值与模块内枚举同值。登记位为追加型且本测试
// 二进制内无启动钩子消费（SeedDefaults 只在管理端启动执行），根包未导出
// 复位钩子，重复登记不影响同进程其他用例。
func TestHostRegistersDefaultSeedViaRootPackageOnly(t *testing.T) {
	rbac.RegisterDefaultSeed(hostSeed{})

	s := hostSeed{}
	tree := s.MenuTree()
	require.Len(t, tree, 1, "菜单树根节点")
	page := tree[0].Children
	require.Len(t, page, 1, "目录下页面")
	button := page[0].Children
	require.Len(t, button, 1, "页面下按钮")
	assert.Equal(t, []rbac.MenuType{rbac.MenuTypeDirectory, rbac.MenuTypePage, rbac.MenuTypeButton},
		[]rbac.MenuType{tree[0].Type, page[0].Type, button[0].Type})

	roles := s.RoleSeeds()
	require.Len(t, roles, 4, "预置角色四种数据范围各一")
	assert.Equal(t, []string{"/host/pages"}, roles[0].Menus, "预置角色的菜单绑定引用（前端路由 path）")
	scopes := make([]rbac.DataScope, 0, len(roles))
	for _, r := range roles {
		scopes = append(scopes, r.DataScope)
	}
	assert.Equal(t, []rbac.DataScope{
		rbac.DataScopeAll, rbac.DataScopeSelfDept, rbac.DataScopeSelfDeptAndChildren, rbac.DataScopeCustom,
	}, scopes)

	// 取值落库（menus.type / roles.data_scope）：根包常量须与模块内枚举同值且稳定
	pinned := []struct {
		name string
		got  uint8
		want uint8
	}{
		{"MenuTypeDirectory", uint8(rbac.MenuTypeDirectory), 1},
		{"MenuTypePage", uint8(rbac.MenuTypePage), 2},
		{"MenuTypeButton", uint8(rbac.MenuTypeButton), 3},
		{"DataScopeAll", uint8(rbac.DataScopeAll), 1},
		{"DataScopeSelfDept", uint8(rbac.DataScopeSelfDept), 2},
		{"DataScopeSelfDeptAndChildren", uint8(rbac.DataScopeSelfDeptAndChildren), 3},
		{"DataScopeCustom", uint8(rbac.DataScopeCustom), 4},
	}
	for _, c := range pinned {
		assert.Equal(t, c.want, c.got, "rbac.%s 取值", c.name)
	}
}
