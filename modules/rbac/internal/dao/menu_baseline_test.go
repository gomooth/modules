package dao

import (
	"context"
	"errors"
	"testing"

	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/model"
)

// baselineMenuSeed 三级基线树：目录 > 页面（目录形态入口，隐藏）> 按钮（复用
// 该页面已解析的入口字面量——非页面节点不得继承）；目录 > 页面（域名形态入口，
// 与前者同一点）；目录 > 页面（入口缺点）。
func baselineMenuSeed() []model.MenuSeed {
	return []model.MenuSeed{{
		Title: "baseline-root", Type: attr.MenuTypeDirectory, Path: "/baseline", Sort: 10,
		Children: []model.MenuSeed{
			{Title: "baseline-page-a", Type: attr.MenuTypePage, Path: "/baseline/a", Permission: "GET /admin/baseline-test/pages", Sort: 1, Hidden: true,
				Children: []model.MenuSeed{
					{Title: "baseline-btn", Type: attr.MenuTypeButton, Permission: "GET /admin/baseline-test/pages", Sort: 1},
				}},
			{Title: "baseline-page-b", Type: attr.MenuTypePage, Path: "/baseline/b", Permission: "GET /baseline-test/pages", Sort: 2},
			{Title: "baseline-page-c", Type: attr.MenuTypePage, Path: "/baseline/c", Permission: "GET /baseline-test/absent", Sort: 3},
		},
	}}
}

// baselineResolve 测试用解析回调：按归一键查内存表。库内行以域名形态登记，
// 目录形态引用经 NormalizeAPIPoint 归一后同样命中。
func baselineResolve(points map[string]uint) func(method, path string) (uint, bool) {
	return func(method, path string) (uint, bool) {
		id, ok := points[model.NormalizeAPIPoint(method, path)]
		return id, ok
	}
}

// menuCountUnscoped 菜单表含软删行计数（基线「已初始化」判据口径）。
func menuCountUnscoped(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var cnt int64
	require.NoError(t, db.Unscoped().Model(&model.Menu{}).Count(&cnt).Error)
	return cnt
}

// baselineCreateFault 基线建线的创建失败注入规格（包级开关非 nil 时生效）。
// 回调只登记一次、从不移除：gorm 移除回调会打 WARN 污染用例输出；生效范围由
// 开关控制——仅本用例置位、结束清 nil，其余用例期间恒 nil、零影响。
type baselineCreateFault struct {
	menuTitle    string // 命中的菜单行标题（空=不命中菜单行）
	bindings     bool   // 是否命中预置角色的权限绑定行
	menuBindings bool   // 是否命中预置角色的菜单绑定行
}

var (
	baselineFault           *baselineCreateFault
	baselineFaultRegistered bool
)

// armBaselineCreateFault 置位创建失败注入（用例结束复位为不生效）。
func armBaselineCreateFault(t *testing.T, f baselineCreateFault) {
	t.Helper()
	db, _ := global.Database().Get(DBName())
	if !baselineFaultRegistered {
		require.NoError(t, db.Callback().Create().Before("gorm:create").Register("test:baseline_create_fault", func(tx *gorm.DB) {
			f := baselineFault
			if f == nil {
				return
			}
			switch dest := tx.Statement.Dest.(type) {
			case *model.Menu:
				if f.menuTitle != "" && dest.Title == f.menuTitle {
					_ = tx.AddError(errors.New("injected create failure"))
				}
			case *[]*model.RolePermission:
				if f.bindings {
					_ = tx.AddError(errors.New("injected bind failure"))
				}
			case *[]*model.RoleMenu:
				if f.menuBindings {
					_ = tx.AddError(errors.New("injected menu bind failure"))
				}
			}
		}))
		baselineFaultRegistered = true
	}
	baselineFault = &f
	t.Cleanup(func() { baselineFault = nil })
}

// rolePermissionIDs 角色的权限点绑定 id 集。
func rolePermissionIDs(t *testing.T, db *gorm.DB, roleID uint) []uint {
	t.Helper()
	var ids []uint
	require.NoError(t, db.Model(&model.RolePermission{}).Where("role_id = ?", roleID).Pluck("permission_id", &ids).Error)
	return ids
}

// roleMenuIDs 角色的菜单绑定 id 集。
func roleMenuIDs(t *testing.T, db *gorm.DB, roleID uint) []uint {
	t.Helper()
	var ids []uint
	require.NoError(t, db.Model(&model.RoleMenu{}).Where("role_id = ?", roleID).Pluck("menu_id", &ids).Error)
	return ids
}

// TestCreateRoleWithBindingsMenuBindings 预置角色的菜单绑定：Menus 引用经回调
// 解析为菜单行 id，与权限点绑定同事务写入 role_menus（命中绑定）；缺行引用
// （回调未命中）与空引用跳过不阻断——角色照建、其余绑定照写（缺行告警在
// 种子解析层，dao 只认回调结论）；无回调零菜单绑定；菜单绑定写入失败时角色
// 行随事务回滚（同生同滚，不留「已建未绑」的半配置角色）。
func TestCreateRoleWithBindingsMenuBindings(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RoleMenu{}, &model.Menu{}))

	// 菜单表硬清空回到首启形态（本包写菜单表的用例各自收尾清理）
	cleanup := func() {
		db.Exec("DELETE FROM role_menus WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'seed-menu-%')")
		db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'seed-menu-%')")
		db.Exec("DELETE FROM menus")
		db.Exec("DELETE FROM permissions WHERE path LIKE '%/seed-menu-test/%'")
		db.Exec("DELETE FROM roles WHERE title LIKE 'seed-menu-%'")
	}
	cleanup()
	t.Cleanup(cleanup)

	root := &model.Menu{Title: "seed-menu-root", Type: attr.MenuTypeDirectory, Path: "/seed-menu", State: 1}
	require.NoError(t, NewMenu().Create(ctx, root))
	page := &model.Menu{Title: "seed-menu-page", Type: attr.MenuTypePage, Path: "/seed-menu/page", ParentID: root.ID, State: 1}
	require.NoError(t, NewMenu().Create(ctx, page))
	perm := &model.Permission{Type: attr.PermissionTypeAPI, Title: "p", Method: "GET", Path: "/seed-menu-test/pages", State: 1}
	require.NoError(t, NewPermission().Create(ctx, perm))
	resolvePerm := baselineResolve(map[string]uint{model.NormalizeAPIPoint("GET", perm.Path): perm.ID})
	resolveMenu := func(path string) (uint, bool) {
		switch path {
		case root.Path:
			return root.ID, true
		case page.Path:
			return page.ID, true
		}
		return 0, false
	}

	// 命中绑定（去重）+ 缺行与空引用跳过；权限点绑定照写
	created, err := NewRole().CreateRoleWithBindings(ctx, model.RoleSeed{
		Title: "seed-menu-role", DataScope: attr.DataScopeAll,
		Menus:       []string{page.Path, root.Path, page.Path, "/seed-menu/absent", ""},
		Permissions: []string{"GET /seed-menu-test/pages"},
	}, resolvePerm, resolveMenu)
	require.NoError(t, err)
	assert.True(t, created, "不存在的预置角色应创建")
	var role model.Role
	require.NoError(t, db.Where("title = ?", "seed-menu-role").First(&role).Error)
	assert.ElementsMatch(t, []uint{root.ID, page.ID}, roleMenuIDs(t, db, role.ID),
		"菜单绑定 = 可解析的 path 集（去重；缺行与空引用不计）")
	assert.ElementsMatch(t, []uint{perm.ID}, rolePermissionIDs(t, db, role.ID), "权限点绑定照写")

	// 同名已存在：跳过零写入（既有菜单绑定不被重置）
	require.NoError(t, db.Where("role_id = ?", role.ID).Delete(&model.RoleMenu{}).Error)
	created, err = NewRole().CreateRoleWithBindings(ctx, model.RoleSeed{
		Title: "seed-menu-role", DataScope: attr.DataScopeAll, Menus: []string{root.Path},
	}, nil, resolveMenu)
	require.NoError(t, err)
	assert.False(t, created, "同名角色已存在不得重建")
	assert.Empty(t, roleMenuIDs(t, db, role.ID), "既有角色的菜单绑定不被种子重置")

	// 无菜单回调：建角色零菜单绑定，权限点绑定不受影响
	created, err = NewRole().CreateRoleWithBindings(ctx, model.RoleSeed{
		Title: "seed-menu-role-nocb", DataScope: attr.DataScopeAll,
		Menus: []string{root.Path}, Permissions: []string{"GET /seed-menu-test/pages"},
	}, resolvePerm, nil)
	require.NoError(t, err)
	assert.True(t, created)
	var nocb model.Role
	require.NoError(t, db.Where("title = ?", "seed-menu-role-nocb").First(&nocb).Error)
	assert.Empty(t, roleMenuIDs(t, db, nocb.ID), "无菜单回调零菜单绑定")
	assert.ElementsMatch(t, []uint{perm.ID}, rolePermissionIDs(t, db, nocb.ID))

	// 菜单绑定写入失败：角色行随事务回滚（经 gorm 创建回调在菜单绑定行建行时
	// 注入失败，方言无关）
	armBaselineCreateFault(t, baselineCreateFault{menuBindings: true})
	created, err = NewRole().CreateRoleWithBindings(ctx, model.RoleSeed{
		Title: "seed-menu-role-halfway", DataScope: attr.DataScopeAll, Menus: []string{root.Path},
	}, nil, resolveMenu)
	require.Error(t, err)
	assert.False(t, created)
	var halfway int64
	require.NoError(t, db.Unscoped().Model(&model.Role{}).Where("title = ?", "seed-menu-role-halfway").Count(&halfway).Error)
	assert.EqualValues(t, 0, halfway, "菜单绑定失败时已建的角色行随事务回滚")
}

// TestCreateBaselineIdempotent 菜单基线与预置角色的一次性建线语义：空表首启
// 建线（树形、字段落库、页面入口经回调落值）；表非空（含软删行）跳过零写入；
// 建线中途失败整树回滚；预置角色同名（含软删）跳过、新建时绑定数等于可解析
// 的 API 点数（目录/域名两形态归一后均可解析）。
func TestCreateBaselineIdempotent(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.Menu{}, &model.RbacUserRole{}))

	// 菜单基线以「含软删全表计数」为已初始化判据——本包写菜单表的用例各自
	// 硬清空回到首启形态并收尾清理；角色与权限点按本用例键清理。
	cleanup := func() {
		db.Exec("DELETE FROM menus")
		db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'baseline-%')")
		db.Exec("DELETE FROM permissions WHERE path LIKE '%/baseline-test/%'")
		db.Exec("DELETE FROM roles WHERE title LIKE 'baseline-%'")
	}
	cleanup()
	t.Cleanup(cleanup)

	// 权限点行按域名隔离形态落库（无 /admin 端口段）
	listPages := &model.Permission{Type: attr.PermissionTypeAPI, Title: "p", Method: "GET", Path: "/baseline-test/pages", State: 1}
	savePage := &model.Permission{Type: attr.PermissionTypeAPI, Title: "p", Method: "POST", Path: "/baseline-test/pages", State: 1}
	for _, p := range []*model.Permission{listPages, savePage} {
		require.NoError(t, NewPermission().Create(ctx, p))
	}
	resolve := baselineResolve(map[string]uint{
		model.NormalizeAPIPoint("GET", listPages.Path): listPages.ID,
		model.NormalizeAPIPoint("POST", savePage.Path): savePage.ID,
	})

	// 空表首启：建线
	created, err := NewMenu().CreateBaseline(ctx, baselineMenuSeed(), resolve)
	require.NoError(t, err)
	assert.True(t, created, "空表首启应建线")

	var menus []model.Menu
	require.NoError(t, db.Order("id asc").Find(&menus).Error)
	require.Len(t, menus, 5, "三级树五行落库")
	byTitle := map[string]model.Menu{}
	for _, m := range menus {
		byTitle[m.Title] = m
	}
	root := byTitle["baseline-root"]
	assert.EqualValues(t, 0, root.ParentID, "根节点 parent_id=0")
	assert.EqualValues(t, 0, root.PermissionID, "目录节点无入口")
	assert.EqualValues(t, 1, root.State, "基线节点启用态")
	pageA := byTitle["baseline-page-a"]
	assert.Equal(t, root.ID, pageA.ParentID, "页面挂在目录下")
	assert.Equal(t, listPages.ID, pageA.PermissionID, "页面入口经回调落值（目录形态引用命中域名形态行）")
	assert.True(t, pageA.Hidden, "隐藏标记随种子")
	assert.Equal(t, 10, root.Sort, "排序随种子")
	btn := byTitle["baseline-btn"]
	assert.Equal(t, pageA.ID, btn.ParentID, "按钮挂在页面下（第三级）")
	assert.EqualValues(t, 0, btn.PermissionID, "按钮节点即使复用已解析页面的入口字面量也不得继承 permission_id")
	pageB := byTitle["baseline-page-b"]
	assert.Equal(t, root.ID, pageB.ParentID)
	assert.Equal(t, listPages.ID, pageB.PermissionID, "域名形态引用归一后命中同一点")
	assert.EqualValues(t, 0, byTitle["baseline-page-c"].PermissionID, "入口缺点置 0 不阻断建线")

	// 空种子：不建线不报错
	created, err = NewMenu().CreateBaseline(ctx, nil, resolve)
	require.NoError(t, err)
	assert.False(t, created, "空种子不建线")

	// 表非空：跳过零写入
	created, err = NewMenu().CreateBaseline(ctx, baselineMenuSeed(), resolve)
	require.NoError(t, err)
	assert.False(t, created, "表非空不得重建基线")
	assert.EqualValues(t, 5, menuCountUnscoped(t, db), "零写入")

	// 含软删行亦视同已初始化：全部软删后仍跳过（管理员删光默认菜单不复活）
	require.NoError(t, db.Where("1 = 1").Delete(&model.Menu{}).Error)
	created, err = NewMenu().CreateBaseline(ctx, baselineMenuSeed(), resolve)
	require.NoError(t, err)
	assert.False(t, created, "含软删行的非空表不得重建基线")
	assert.EqualValues(t, 5, menuCountUnscoped(t, db), "零写入（软删行原样）")

	// 中途失败整树回滚：末级节点建行失败，已建祖先不得留存（经 gorm 创建
	// 回调注入失败，方言无关）
	db.Exec("DELETE FROM menus")
	armBaselineCreateFault(t, baselineCreateFault{menuTitle: "baseline-btn"})
	created, err = NewMenu().CreateBaseline(ctx, baselineMenuSeed(), resolve)
	require.Error(t, err)
	assert.False(t, created)
	assert.EqualValues(t, 0, menuCountUnscoped(t, db), "建线失败整树回滚，不得留半截树")

	// —— 预置角色 ——

	// 新建：启用态；绑定数 = 可解析的 API 点数（两形态归一、同点去重、缺点不计）
	roleSeed := model.RoleSeed{
		Title: "baseline-role", Remark: "baseline", DataScope: attr.DataScopeAll,
		Permissions: []string{
			"GET /admin/baseline-test/pages", // 目录形态
			"POST /baseline-test/pages",      // 域名形态
			"GET /baseline-test/pages",       // 与首条同点（归一去重）
			"DELETE /baseline-test/absent",   // 缺点跳过
		},
	}
	created, err = NewRole().CreateRoleWithBindings(ctx, roleSeed, resolve, nil)
	require.NoError(t, err)
	assert.True(t, created, "不存在的预置角色应创建")

	var role model.Role
	require.NoError(t, db.Where("title = ?", "baseline-role").First(&role).Error)
	assert.EqualValues(t, 1, role.State, "预置角色启用态")
	assert.Equal(t, attr.DataScopeAll, role.DataScope, "数据范围随种子")
	assert.Equal(t, "baseline", role.Remark)
	assert.ElementsMatch(t, []uint{listPages.ID, savePage.ID}, rolePermissionIDs(t, db, role.ID),
		"绑定数等于可解析的 API 点数（归一去重、缺点不计）")

	// 同名已存在：跳过零写入
	created, err = NewRole().CreateRoleWithBindings(ctx, roleSeed, resolve, nil)
	require.NoError(t, err)
	assert.False(t, created, "同名角色已存在不得重建")

	// 停用后仍在：跳过（绝不重置既有角色授权）
	require.NoError(t, db.Model(&model.Role{}).Where("id = ?", role.ID).Update("state", 0).Error)
	created, err = NewRole().CreateRoleWithBindings(ctx, roleSeed, resolve, nil)
	require.NoError(t, err)
	assert.False(t, created, "停用的同名角色不得重建")
	var disabled model.Role
	require.NoError(t, db.Where("title = ?", "baseline-role").First(&disabled).Error)
	assert.EqualValues(t, 0, disabled.State, "既有角色的启停不被种子改写")
	assert.ElementsMatch(t, []uint{listPages.ID, savePage.ID}, rolePermissionIDs(t, db, disabled.ID), "既有授权不被重置")

	// 软删同名：跳过不复活
	require.NoError(t, db.Delete(&model.Role{}, role.ID).Error)
	created, err = NewRole().CreateRoleWithBindings(ctx, roleSeed, resolve, nil)
	require.NoError(t, err)
	assert.False(t, created, "软删的同名角色不得重建")
	var unscopedCnt int64
	require.NoError(t, db.Unscoped().Model(&model.Role{}).Where("title = ?", "baseline-role").Count(&unscopedCnt).Error)
	assert.EqualValues(t, 1, unscopedCnt, "不得另建第二行")

	// 未设数据范围：取最窄（本部门）；无回调：建角色零绑定
	created, err = NewRole().CreateRoleWithBindings(ctx, model.RoleSeed{Title: "baseline-noscope", Permissions: []string{"GET /admin/baseline-test/pages"}}, nil, nil)
	require.NoError(t, err)
	assert.True(t, created)
	var noscope model.Role
	require.NoError(t, db.Where("title = ?", "baseline-noscope").First(&noscope).Error)
	assert.Equal(t, attr.DataScopeSelfDept, noscope.DataScope, "未设数据范围取最窄")
	assert.Empty(t, rolePermissionIDs(t, db, noscope.ID), "无解析回调零绑定")

	// 非法数据范围 / 自定义数据范围 / 空标题：参数错误不落库
	created, err = NewRole().CreateRoleWithBindings(ctx, model.RoleSeed{Title: "baseline-badscope", DataScope: attr.DataScope(9)}, resolve, nil)
	assert.False(t, created)
	assert.True(t, xerror.IsXCode(err, xcode.DBRequestParamError), "非法数据范围应报参数错误，got %v", err)
	created, err = NewRole().CreateRoleWithBindings(ctx, model.RoleSeed{Title: "baseline-custom", DataScope: attr.DataScopeCustom}, resolve, nil)
	assert.False(t, created)
	assert.True(t, xerror.IsXCode(err, xcode.DBRequestParamError), "自定义数据范围不携带部门集（建出的角色看不到任何数据）应报参数错误，got %v", err)
	created, err = NewRole().CreateRoleWithBindings(ctx, model.RoleSeed{Title: ""}, resolve, nil)
	assert.False(t, created)
	assert.True(t, xerror.IsXCode(err, xcode.DBRequestParamError), "空标题应报参数错误，got %v", err)
	for _, title := range []string{"baseline-badscope", "baseline-custom"} {
		var cnt int64
		require.NoError(t, db.Model(&model.Role{}).Where("title = ?", title).Count(&cnt).Error)
		assert.EqualValues(t, 0, cnt, "参数错误不得落库：%s", title)
	}

	// 绑定写入失败：已建的角色行随事务回滚（不留「已建未绑」的半配置角色；
	// 经 gorm 创建回调在绑定行建行时注入失败，方言无关）
	armBaselineCreateFault(t, baselineCreateFault{bindings: true})
	created, err = NewRole().CreateRoleWithBindings(ctx, model.RoleSeed{
		Title: "baseline-halfway", DataScope: attr.DataScopeAll, Permissions: []string{"GET /admin/baseline-test/pages"},
	}, resolve, nil)
	require.Error(t, err)
	assert.False(t, created)
	var halfway int64
	require.NoError(t, db.Unscoped().Model(&model.Role{}).Where("title = ?", "baseline-halfway").Count(&halfway).Error)
	assert.EqualValues(t, 0, halfway, "绑定失败角色行一并回滚")
}

// TestCreateBaselineRejectsInvalidSeeds 菜单种子校验（写库前，与预置角色种子同
// 口径）：空标题（根或任一子孙节点）、非法菜单类型 → 请求参数错误，零写入、
// 不触达入口解析回调。校验先于「表非空即已初始化」判定——非法种子无论表态
// 一律报参数错误，不会被当作「跳过」静默吞掉。
func TestCreateBaselineRejectsInvalidSeeds(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())
	require.NoError(t, db.AutoMigrate(&model.Menu{}))
	t.Cleanup(func() { db.Exec("DELETE FROM menus WHERE title LIKE 'baseline-invalid-%'") })
	before := menuCountUnscoped(t, db)

	resolverCalled := false
	resolve := func(method, path string) (uint, bool) { resolverCalled = true; return 0, false }

	cases := []struct {
		name string
		seed model.MenuSeed
	}{
		{"根节点空标题", model.MenuSeed{Title: "", Type: attr.MenuTypeDirectory}},
		{"子孙节点空标题", model.MenuSeed{Title: "baseline-invalid-root", Type: attr.MenuTypeDirectory,
			Children: []model.MenuSeed{{Title: "", Type: attr.MenuTypePage}}}},
		{"根节点非法类型", model.MenuSeed{Title: "baseline-invalid-root", Type: attr.MenuType(0)}},
		{"子孙节点非法类型", model.MenuSeed{Title: "baseline-invalid-root", Type: attr.MenuTypeDirectory,
			Children: []model.MenuSeed{{Title: "baseline-invalid-child", Type: attr.MenuType(9)}}}},
	}
	for _, tc := range cases {
		created, err := NewMenu().CreateBaseline(ctx, []model.MenuSeed{tc.seed}, resolve)
		assert.False(t, created, "%s：不得建线", tc.name)
		assert.True(t, xerror.IsXCode(err, xcode.DBRequestParamError), "%s：应报请求参数错误，got %v", tc.name, err)
	}
	assert.False(t, resolverCalled, "非法种子在触达入口解析回调前即拒")
	assert.Equal(t, before, menuCountUnscoped(t, db), "非法种子零写入")
}
