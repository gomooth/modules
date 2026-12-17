package dao

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/model"
)

// TestFirstByAPIPointNotFound 不存在的权限点返回 (nil, nil)：不存在是正常
// 分支（sync 命令据此走新建），与真实读错误（连接失败等）必须可区分。
func TestFirstByAPIPointNotFound(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())
	require.NoError(t, db.AutoMigrate(&model.Permission{}))

	p, err := NewPermission().FirstByAPIPoint(ctx, "GET", "/admin/rbac/none-such-path")
	require.NoError(t, err, "不存在不应是错误（sync 命令依赖 nil 区分新建分支）")
	assert.Nil(t, p)
}

// TestConvergeDuplicateAPIPoints 存量重复权限点收敛：同 (method, path, type)
// 组内保留最小 id；指向其余行的角色绑定先迁移（已绑不重复建），再软删多余行
// ——迁移先行保证绑在较大 id 上的角色不静默失去权限点。
func TestConvergeDuplicateAPIPoints(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserPermission{}))

	cleanup := func() {
		db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'conv-test-%')")
		db.Exec("DELETE FROM permissions WHERE path LIKE '/conv-test/%'")
		db.Exec("DELETE FROM roles WHERE title LIKE 'conv-test-%'")
	}
	cleanup()
	t.Cleanup(cleanup)

	const method = "GET"
	const path = "/conv-test/dup"

	// 种子：同点 3 行（id 1/2/3）+ 两角色，绑定分别落在 id 2、id 3 上；
	// 角色 conv-a 在保留行 id 1 上已有绑定（迁移去重不重复建）。
	ids := make([]uint, 0, 3)
	for i := 0; i < 3; i++ {
		p := &model.Permission{Type: attr.PermissionTypeAPI, Title: "dup", Method: method, Path: path, State: 1}
		require.NoError(t, NewPermission().Create(ctx, p))
		ids = append(ids, p.ID)
	}
	keep, extraA, extraB := ids[0], ids[1], ids[2]

	roleA := &model.Role{Title: "conv-test-a", State: 1}
	roleB := &model.Role{Title: "conv-test-b", State: 1}
	require.NoError(t, NewRole().Create(ctx, roleA))
	require.NoError(t, NewRole().Create(ctx, roleB))
	require.NoError(t, NewRolePermission().Creates(ctx, []*model.RolePermission{
		{RoleID: roleA.ID, PermissionID: keep},   // 保留行既有绑定
		{RoleID: roleA.ID, PermissionID: extraA}, // 待迁移（迁移后与上行重复→去重不建）
		{RoleID: roleB.ID, PermissionID: extraB}, // 待迁移（角色权限不丢的关键）
	}))

	merged, moved, err := NewPermission().ConvergeDuplicateAPIPoints(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(2), merged, "多余行收敛 2 行")
	assert.Equal(t, int64(1), moved, "只迁移 1 条绑定（另一条与保留行既有绑定重复）")

	// 存活权限点只剩保留行
	var alive []model.Permission
	require.NoError(t, db.Where("path = ? AND deleted_at IS NULL", path).Find(&alive).Error)
	require.Len(t, alive, 1)
	assert.Equal(t, keep, alive[0].ID)

	// 绑定终态：两角色的活绑定都在保留行上，多余行上无活绑定
	var binds []model.RolePermission
	require.NoError(t, db.Where("role_id IN ? AND deleted_at IS NULL", []uint{roleA.ID, roleB.ID}).Find(&binds).Error)
	require.Len(t, binds, 2, "每角色恰好一条活绑定")
	for _, b := range binds {
		assert.Equal(t, keep, b.PermissionID, "绑定应全部指向保留行")
	}

	// 绑在较大 id 上的角色（conv-b 绑在最大 id）收敛后权限不丢——角色维度的
	// 活绑定仍在保留行上（上方 binds 断言已覆盖，此处显式点名）
	var roleBKeep int64
	require.NoError(t, db.Model(&model.RolePermission{}).
		Where("role_id = ? AND permission_id = ? AND deleted_at IS NULL", roleB.ID, keep).
		Count(&roleBKeep).Error)
	assert.Equal(t, int64(1), roleBKeep, "绑在较大 id 上的角色收敛后权限不丢")
}

// TestConvergeResurrectsSoftDeletedBinding 收敛的软删占用边界：保留行上只有
// 一条已软删绑定（角色「解绑保留行后绑多余行」的历史序列即触达）时，指向
// 多余行的活绑定经复活迁移落到保留行——DB 唯一键不区分软删，直接改指会撞
// uk_role_permission，角色不得两头落空。
func TestConvergeResurrectsSoftDeletedBinding(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserPermission{}))

	cleanup := func() {
		db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'conv-res-%')")
		db.Exec("DELETE FROM permissions WHERE path LIKE '/conv-res/%'")
		db.Exec("DELETE FROM roles WHERE title LIKE 'conv-res-%'")
	}
	cleanup()
	t.Cleanup(cleanup)

	const method = "GET"
	const path = "/conv-res/dup"
	ids := make([]uint, 0, 3)
	for i := 0; i < 3; i++ {
		p := &model.Permission{Type: attr.PermissionTypeAPI, Title: "dup", Method: method, Path: path, State: 1}
		require.NoError(t, NewPermission().Create(ctx, p))
		ids = append(ids, p.ID)
	}
	keep, extra := ids[0], ids[2]

	role := &model.Role{Title: "conv-res-r", State: 1}
	require.NoError(t, NewRole().Create(ctx, role))
	// 历史序列：先绑保留行 → 解绑（软删，DB 唯一键仍占用）→ 绑多余行（活）
	require.NoError(t, NewRolePermission().Creates(ctx, []*model.RolePermission{{RoleID: role.ID, PermissionID: keep}}))
	require.NoError(t, db.Model(&model.RolePermission{}).
		Where("role_id = ? AND permission_id = ?", role.ID, keep).
		Update("deleted_at", time.Now()).Error)
	require.NoError(t, NewRolePermission().Creates(ctx, []*model.RolePermission{{RoleID: role.ID, PermissionID: extra}}))

	merged, moved, err := NewPermission().ConvergeDuplicateAPIPoints(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(2), merged, "多余行收敛 2 行")
	assert.Equal(t, int64(1), moved, "活绑定经复活迁移 1 条")

	var alive []model.Permission
	require.NoError(t, db.Where("path = ? AND deleted_at IS NULL", path).Find(&alive).Error)
	require.Len(t, alive, 1)
	assert.Equal(t, keep, alive[0].ID)

	// 角色在保留行上有活绑定，权限不丢
	var live int64
	require.NoError(t, db.Model(&model.RolePermission{}).
		Where("role_id = ? AND permission_id = ? AND deleted_at IS NULL", role.ID, keep).
		Count(&live).Error)
	assert.Equal(t, int64(1), live, "保留行应复活出角色的活绑定")
}

// TestConvergeSkipsNonAPIPoints 收敛只针对 API 类型权限点：菜单点/数据点的
// method/path 均为空串，若纳入分组会被整组合并、角色绑定被改指——授权边界
// 不得被静默抹平。
func TestConvergeSkipsNonAPIPoints(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserPermission{}))

	cleanup := func() {
		db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'conv-nonapi-%')")
		db.Exec("DELETE FROM permissions WHERE title LIKE 'conv-nonapi-%'")
		db.Exec("DELETE FROM roles WHERE title LIKE 'conv-nonapi-%'")
	}
	cleanup()
	t.Cleanup(cleanup)

	// 种子：两行不同菜单点（method/path 空串）+ 两行不同数据点，各绑一个角色
	menuX := &model.Permission{Type: attr.PermissionTypeMenu, Title: "conv-nonapi-menu-x", State: 1}
	menuY := &model.Permission{Type: attr.PermissionTypeMenu, Title: "conv-nonapi-menu-y", State: 1}
	dataX := &model.Permission{Type: attr.PermissionTypeData, Title: "conv-nonapi-data-x", State: 1}
	dataY := &model.Permission{Type: attr.PermissionTypeData, Title: "conv-nonapi-data-y", State: 1}
	roleA := &model.Role{Title: "conv-nonapi-a", State: 1}
	roleB := &model.Role{Title: "conv-nonapi-b", State: 1}
	for _, p := range []*model.Permission{menuX, menuY, dataX, dataY} {
		require.NoError(t, NewPermission().Create(ctx, p))
	}
	require.NoError(t, NewRole().Create(ctx, roleA))
	require.NoError(t, NewRole().Create(ctx, roleB))
	require.NoError(t, NewRolePermission().Creates(ctx, []*model.RolePermission{
		{RoleID: roleA.ID, PermissionID: menuX.ID},
		{RoleID: roleB.ID, PermissionID: menuY.ID},
	}))

	merged, moved, err := NewPermission().ConvergeDuplicateAPIPoints(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(0), merged, "非 API 类型权限点不得收敛")
	assert.Equal(t, int64(0), moved, "非 API 类型权限点的绑定不得迁移")

	for _, id := range []uint{menuX.ID, menuY.ID, dataX.ID, dataY.ID} {
		var cnt int64
		require.NoError(t, db.Model(&model.Permission{}).
			Where("id = ? AND deleted_at IS NULL", id).Count(&cnt).Error)
		assert.Equal(t, int64(1), cnt, "非 API 权限点行应原样存活")
	}
	var roleBBind int64
	require.NoError(t, db.Model(&model.RolePermission{}).
		Where("role_id = ? AND permission_id = ? AND deleted_at IS NULL", roleB.ID, menuY.ID).
		Count(&roleBBind).Error)
	assert.Equal(t, int64(1), roleBBind, "角色绑定不得被改指到别的权限点")
}

// TestPermissionModifyRollsBackOnMenuWriteFailure 名称/启停与归属菜单单事务写入：
// 归属写失败时先行的名称/启停写随事务回滚——半途落库会让刚停用的权限点按缓存
// 继续授权至 TTL 到期，且该路径上的缓存失效调用被跳过；不携带归属时只写名称/
// 启停、归属现值不动。故障经包级注入缝模拟（仅测试设置）。
func TestPermissionModifyRollsBackOnMenuWriteFailure(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())
	require.NoError(t, db.AutoMigrate(&model.Permission{}, &model.Menu{}))

	cleanup := func() {
		db.Exec("DELETE FROM menus WHERE path LIKE '/perm-modify-dao%'")
		db.Exec("DELETE FROM permissions WHERE path LIKE '/perm-modify-dao/%'")
	}
	cleanup()
	t.Cleanup(cleanup)

	menu := &model.Menu{Title: "perm-modify-dao-m", Type: attr.MenuTypePage, Path: "/perm-modify-dao-m", Sort: 1, State: 1}
	require.NoError(t, NewMenu().Create(ctx, menu))
	p := &model.Permission{Type: attr.PermissionTypeAPI, Title: "perm-modify-dao-origin", Method: "GET", Path: "/perm-modify-dao/p", State: 1}
	require.NoError(t, NewPermission().Create(ctx, p))

	// 归属写注入失败：名称与启停（停用）同事务回滚
	permWriteFaultHook = func(step string) error {
		if step == writePermMenuID {
			return errors.New("injected: menu_id write failed")
		}
		return nil
	}
	err := NewPermission().Modify(ctx, p.ID, "perm-modify-dao-renamed", 0, &menu.ID)
	permWriteFaultHook = nil
	require.Error(t, err, "归属写失败须上抛")

	var row model.Permission
	require.NoError(t, db.Where("id = ?", p.ID).First(&row).Error)
	assert.Equal(t, "perm-modify-dao-origin", row.Title, "名称写随事务回滚")
	assert.Equal(t, int8(1), row.State, "停用写随事务回滚——不得按缓存继续授权")
	assert.Nil(t, row.MenuID, "归属未落")

	// 无故障：两写同落
	require.NoError(t, NewPermission().Modify(ctx, p.ID, "perm-modify-dao-renamed", 0, &menu.ID))
	require.NoError(t, db.Where("id = ?", p.ID).First(&row).Error)
	assert.Equal(t, "perm-modify-dao-renamed", row.Title)
	assert.Equal(t, int8(0), row.State)
	require.NotNil(t, row.MenuID)
	assert.Equal(t, menu.ID, *row.MenuID)

	// 不携带归属：只写名称/启停，归属现值不动
	require.NoError(t, NewPermission().Modify(ctx, p.ID, "perm-modify-dao-again", 1, nil))
	require.NoError(t, db.Where("id = ?", p.ID).First(&row).Error)
	assert.Equal(t, "perm-modify-dao-again", row.Title)
	assert.Equal(t, int8(1), row.State)
	require.NotNil(t, row.MenuID)
	assert.Equal(t, menu.ID, *row.MenuID, "不携带归属时现值不动")
}

// TestPermissionUserIDsOfPermission 按权限点反查持有用户 id：精确 (method, path)
// 双形态定位启用 API 点 → 「启用角色路径 ∪ 账号直授」两路并集去重升序。
// 排除面：停用点、非 API 类型点、软删点行；停用角色、软删绑定；仅持 super
// 的账号（全权是短路语义，不经权限点绑定放权）。原始两路结果按 [305, 301]
// 与 [303, 301] 拼接——排序与去重都可观察。
func TestPermissionUserIDsOfPermission(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{},
		&model.RbacUserPermission{}))

	cleanup := func() {
		db.Exec("DELETE FROM rbac_user_permissions WHERE user_id BETWEEN 301 AND 309")
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id BETWEEN 301 AND 309")
		db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'uwp-test-%')")
		db.Exec("DELETE FROM permissions WHERE path LIKE '%/uwp-test/%'")
		db.Exec("DELETE FROM roles WHERE title LIKE 'uwp-test-%'")
	}
	cleanup()
	t.Cleanup(cleanup)

	// 同 (method, path) 四行：目标点（目录隔离形态落库）/ 停用行 / 非 API 类型行 / 软删行
	newPerm := func(typ attr.PermissionType, state int8, deleted bool) *model.Permission {
		p := &model.Permission{Type: typ, Title: "uwp", Method: "POST", Path: "/admin/uwp-test/approve", State: state}
		require.NoError(t, NewPermission().Create(ctx, p))
		if deleted {
			require.NoError(t, db.Delete(&model.Permission{}, p.ID).Error)
		}
		return p
	}
	perm := newPerm(attr.PermissionTypeAPI, 1, false)
	disabledPerm := newPerm(attr.PermissionTypeAPI, 0, false)
	menuPerm := newPerm(attr.PermissionTypeMenu, 1, false)
	deletedPerm := newPerm(attr.PermissionTypeAPI, 1, true)

	super, err := NewRole().FirstByTitle(ctx, "super")
	if err != nil {
		super = &model.Role{Title: "super", State: 1}
		require.NoError(t, NewRole().Create(ctx, super))
	}
	enabled := &model.Role{Title: "uwp-test-enabled", State: 1}
	disabled := &model.Role{Title: "uwp-test-disabled", State: 0}
	deletedBind := &model.Role{Title: "uwp-test-deleted-bind", State: 1}
	holderDeleted := &model.Role{Title: "uwp-test-holder-deleted", State: 1}
	holderMenu := &model.Role{Title: "uwp-test-holder-menu", State: 1}
	for _, r := range []*model.Role{enabled, disabled, deletedBind, holderDeleted, holderMenu} {
		require.NoError(t, NewRole().Create(ctx, r))
	}
	require.NoError(t, NewRolePermission().Creates(ctx, []*model.RolePermission{
		{RoleID: enabled.ID, PermissionID: perm.ID},
		{RoleID: disabled.ID, PermissionID: perm.ID},
		{RoleID: deletedBind.ID, PermissionID: perm.ID},
		{RoleID: holderDeleted.ID, PermissionID: deletedPerm.ID},
		{RoleID: holderMenu.ID, PermissionID: menuPerm.ID},
	}))
	require.NoError(t, NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{
		{UserID: 305, RoleID: enabled.ID},
		{UserID: 301, RoleID: enabled.ID},
		{UserID: 302, RoleID: disabled.ID},
		{UserID: 304, RoleID: super.ID},
		{UserID: 306, RoleID: deletedBind.ID},
		{UserID: 307, RoleID: holderDeleted.ID},
		{UserID: 308, RoleID: holderMenu.ID},
	}))
	// 306 的绑定软删（唯一索引仍占位，清理由硬删收尾）
	require.NoError(t, db.Where("user_id = ?", 306).Delete(&model.RbacUserRole{}).Error)
	require.NoError(t, NewRbacUserPermission().Creates(ctx, []*model.RbacUserPermission{
		{UserID: 303, PermissionID: perm.ID},
		{UserID: 301, PermissionID: perm.ID},
		{UserID: 309, PermissionID: disabledPerm.ID},
	}))

	want := []uint{301, 303, 305}
	got, err := NewPermission().UserIDsOfPermission(ctx, "POST", "/admin/uwp-test/approve")
	require.NoError(t, err)
	assert.Equal(t, want, got, "启用角色持有者(305/301) + 直授(303/301)：双通道 301 只出现一次、升序")

	got, err = NewPermission().UserIDsOfPermission(ctx, "POST", "/uwp-test/approve")
	require.NoError(t, err)
	assert.Equal(t, want, got, "去 /admin 前缀的域名隔离形态同结果")

	got, err = NewPermission().UserIDsOfPermission(ctx, "GET", "/admin/uwp-test/approve")
	require.NoError(t, err)
	assert.NotNil(t, got)
	assert.Empty(t, got, "method 不匹配无点命中，返回空集（非 nil）")

	got, err = NewPermission().UserIDsOfPermission(ctx, "POST", "/uwp-test/none")
	require.NoError(t, err)
	assert.NotNil(t, got)
	assert.Empty(t, got, "不存在的权限点返回空集（非 nil）")
}

// TestPermissionUserIDsOfPermissionExactMatchOnly 反查的点定位为注册形态精确
// 匹配：库内 ":id" 段行与 "/*" 尾缀行都不被具体请求 path 命中（与授权判定
// HasPermission 吃请求 path 的通配展开不对称——反查吃路由字面量），只有按
// 注册形态查才命中。
func TestPermissionUserIDsOfPermissionExactMatchOnly(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{}))

	cleanup := func() {
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id = 311")
		db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'uwp-exact-%')")
		db.Exec("DELETE FROM permissions WHERE path LIKE '%/uwp-exact/%'")
		db.Exec("DELETE FROM roles WHERE title LIKE 'uwp-exact-%'")
	}
	cleanup()
	t.Cleanup(cleanup)

	paramPerm := &model.Permission{Type: attr.PermissionTypeAPI, Title: "审批", Method: "POST", Path: "/admin/uwp-exact/changes/:id/approve", State: 1}
	prefixPerm := &model.Permission{Type: attr.PermissionTypeAPI, Title: "列表", Method: "GET", Path: "/admin/uwp-exact/list/*", State: 1}
	for _, p := range []*model.Permission{paramPerm, prefixPerm} {
		require.NoError(t, NewPermission().Create(ctx, p))
	}
	holder := &model.Role{Title: "uwp-exact-holder", State: 1}
	require.NoError(t, NewRole().Create(ctx, holder))
	require.NoError(t, NewRolePermission().Creates(ctx, []*model.RolePermission{
		{RoleID: holder.ID, PermissionID: paramPerm.ID},
		{RoleID: holder.ID, PermissionID: prefixPerm.ID},
	}))
	require.NoError(t, NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{{UserID: 311, RoleID: holder.ID}}))

	got, err := NewPermission().UserIDsOfPermission(ctx, "POST", "/admin/uwp-exact/changes/123/approve")
	require.NoError(t, err)
	assert.Empty(t, got, "具体请求 path 不命中 \":id\" 段注册行（不展开）")
	got, err = NewPermission().UserIDsOfPermission(ctx, "GET", "/admin/uwp-exact/list/1")
	require.NoError(t, err)
	assert.Empty(t, got, "具体请求 path 不命中 \"/*\" 尾缀注册行（不展开）")
	got, err = NewPermission().UserIDsOfPermission(ctx, "POST", "/admin/uwp-exact/changes/:id/approve")
	require.NoError(t, err)
	assert.Equal(t, []uint{311}, got, "按注册形态查才命中")
}
