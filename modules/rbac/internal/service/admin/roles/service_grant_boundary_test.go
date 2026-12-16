package roles

import (
	"context"
	"testing"

	"github.com/gomooth/xerror"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
)

// ensureSuperRole 保留角色 super 就位且启用（幂等）。
func ensureSuperRole(t *testing.T) *model.Role {
	t.Helper()
	db, _ := global.Database().Get(dao.DBName())
	super := &model.Role{Title: core.RoleSuper, State: 1, DataScope: 1}
	require.NoError(t, db.Where("title = ?", core.RoleSuper).
		Assign(model.Role{State: 1, DataScope: 1}).FirstOrCreate(super).Error)
	return super
}

// bindSuper 给用户绑定 super（幂等，只认有效绑定）。
func bindSuper(t *testing.T, userID uint) *model.Role {
	t.Helper()
	super := ensureSuperRole(t)
	_, err := dao.NewRbacUserRole().BindFirstOrCreate(context.Background(), userID, super.ID)
	require.NoError(t, err)
	return super
}

// assertServiceCode 断言 service 返回指定业务码。
func assertServiceCode(t *testing.T, err error, code int) {
	t.Helper()
	require.Error(t, err)
	assert.True(t, xerror.IsErrorCode(err, code), "应返回业务码 %d，got %v", code, err)
}

// TestReplaceUserRolesTxRecheckClosesTOCTOU 预检与事务之间的窗口：预检放行
// 后、事务执行前操作者失去所授角色 → 事务内复查拒绝、零变更。
func TestReplaceUserRolesTxRecheckClosesTOCTOU(t *testing.T) {
	setupRoles(t)
	ensureSuperRole(t)
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())

	// 操作者 601：非 super，持 high；目标 602：无绑定。请求把 high 授予 602——
	// 预检时 high 在操作者持有集内，放行。
	high, err := new(Service).Create(ctx, &CreateRequest{Title: "svc-roles-high", State: 1, DataScope: 1})
	require.NoError(t, err)
	require.NoError(t, dao.NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{{UserID: 601, RoleID: high.ID}}))

	// 窗口注入：预检通过后、事务执行前，操作者的 high 绑定被收回
	beforeReplaceUserRolesTxHook = func() {
		require.NoError(t, db.Where("user_id = ? AND role_id = ?", 601, high.ID).
			Delete(&model.RbacUserRole{}).Error)
	}
	t.Cleanup(func() { beforeReplaceUserRolesTxHook = nil })

	err = new(Service).ReplaceUserRoles(ctx, 601, 602, []uint{high.ID})
	assertServiceCode(t, err, ecode.RoleGrantExceedsActor.Code())

	var cnt int64
	require.NoError(t, db.Model(&model.RbacUserRole{}).Where("user_id = ?", 602).Count(&cnt).Error)
	assert.Zero(t, cnt, "拒绝时零变更")
}

// TestReplaceUserRolesPrecheckSameRuleOrder 预检与事务守卫同一规则序，不进
// 事务即拒：最后持有人（101022）→ 授 super 资格（101024）→ 自摘 super
// （101023）→ 授予范围（101026）；规则序靠前的先判，被拒时零变更。
func TestReplaceUserRolesPrecheckSameRuleOrder(t *testing.T) {
	setupRoles(t)
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	super := bindSuper(t, 603) // 操作者 603=super 持有人（先用例内另一位持有人在，后清掉）
	bindSuper(t, 604)
	low, err := new(Service).Create(ctx, &CreateRequest{Title: "svc-roles-low", State: 1, DataScope: 1})
	require.NoError(t, err)
	require.NoError(t, dao.NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{{UserID: 601, RoleID: low.ID}}))
	svc := new(Service)

	// 非 super 601 给 602 授 super：授 super 资格拒绝先于范围拒绝
	assertServiceCode(t, svc.ReplaceUserRoles(ctx, 601, 602, []uint{super.ID, low.ID}),
		ecode.RoleSuperPrivilegeRequired.Code())
	// 非 super 601 给 super 持有人 603 追加自己持有的角色：仍拒
	assertServiceCode(t, svc.ReplaceUserRoles(ctx, 601, 603, []uint{super.ID, low.ID}),
		ecode.RoleSuperPrivilegeRequired.Code())
	// 非 super 601 给 super 持有人 603 摘 super（唯一持有人场景之外）：仍拒
	assertServiceCode(t, svc.ReplaceUserRoles(ctx, 601, 603, []uint{low.ID}),
		ecode.RoleSuperPrivilegeRequired.Code())
	// 非 super 601 给 602 授未持有角色：范围拒绝
	assertServiceCode(t, svc.ReplaceUserRoles(ctx, 601, 602, []uint{99999}),
		ecode.RoleGrantExceedsActor.Code())

	// 持有人 603 给自己摘 super：另有持有人 604 → 自摘拒绝 101023
	assertServiceCode(t, svc.ReplaceUserRoles(ctx, 603, 603, []uint{low.ID}),
		ecode.RoleSelfSuperRevokeDenied.Code())

	// 清掉 604 后 603 成唯一持有人：同一请求改判最后持有人 101022
	// （规则序靠前，不被自摘拒绝抢占）
	require.NoError(t, db.Where("user_id = ?", 604).Delete(&model.RbacUserRole{}).Error)
	assertServiceCode(t, svc.ReplaceUserRoles(ctx, 603, 603, []uint{low.ID}),
		ecode.SuperHolderProtected.Code())

	// 零变更：602 无绑定、603 仍持 super、601 仍持 low
	var cnt int64
	require.NoError(t, db.Model(&model.RbacUserRole{}).Where("user_id = ?", 602).Count(&cnt).Error)
	assert.Zero(t, cnt)
	ids, err := dao.NewRbacUserRole().RoleIDsOfUser(ctx, 603)
	require.NoError(t, err)
	assert.Equal(t, []uint{super.ID}, ids)
	ids, err = dao.NewRbacUserRole().RoleIDsOfUser(ctx, 601)
	require.NoError(t, err)
	assert.Equal(t, []uint{low.ID}, ids)
}

// seedDirectPermission 建一个启用的 API 权限点（用例后清理）。
func seedDirectPermission(t *testing.T, name string) *model.Permission {
	t.Helper()
	db, _ := global.Database().Get(dao.DBName())
	p := &model.Permission{Type: attr.PermissionTypeAPI, Title: "svc-direct-" + name, Method: "GET",
		Path: "/admin/rbac/svc-direct/" + name, State: 1}
	require.NoError(t, db.Create(p).Error)
	t.Cleanup(func() { db.Exec("DELETE FROM permissions WHERE id = ?", p.ID) })
	return p
}

// TestReplaceUserPermissionsPrecheckRejectsWithoutTx 预检与事务内判定出自同一判定
// 函数：越界请求在预检即拒（与事务内同一业务码）、不进事务——事务执行前的注入缝
// 不被触达；放行路径触达注入缝。
func TestReplaceUserPermissionsPrecheckRejectsWithoutTx(t *testing.T) {
	setupRoles(t)
	super := ensureSuperRole(t)
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())

	// 操作者 601 非 super 经角色只持有 p1；p2 无人持有
	p1, p2 := seedDirectPermission(t, "p1"), seedDirectPermission(t, "p2")
	role, err := new(Service).Create(ctx, &CreateRequest{Title: "svc-roles-direct-pre", State: 1, DataScope: 1})
	require.NoError(t, err)
	require.NoError(t, db.Create(&model.RolePermission{RoleID: role.ID, PermissionID: p1.ID}).Error)
	require.NoError(t, db.Create(&model.RbacUserRole{UserID: 601, RoleID: role.ID}).Error)
	_, berr := dao.NewRbacUserRole().BindFirstOrCreate(ctx, 603, super.ID)
	require.NoError(t, berr)

	txEntered := false
	beforeReplaceUserPermissionsTxHook = func() { txEntered = true }
	t.Cleanup(func() { beforeReplaceUserPermissionsTxHook = nil })
	svc := new(Service)

	// 新增未持有（101025）、对 super 持有人直授（101024）：预检即拒（同一判定函数
	// 给出的业务码，与事务内一致）
	assertServiceCode(t, svc.ReplaceUserPermissions(ctx, 601, 602, []uint{p2.ID}), ecode.AuthorizationExceedsActor.Code())
	assertServiceCode(t, svc.ReplaceUserPermissions(ctx, 601, 603, []uint{p1.ID}), ecode.RoleSuperPrivilegeRequired.Code())
	assert.False(t, txEntered, "预检拒绝不进事务")

	// 授自己持有的 p1：预检放行 → 进入事务
	require.NoError(t, svc.ReplaceUserPermissions(ctx, 601, 602, []uint{p1.ID}))
	assert.True(t, txEntered, "预检通过后进入事务")
}

// TestReplaceUserPermissionsTxRecheckClosesTOCTOU 预检与事务之间的窗口：预检放行
// 后、事务执行前操作者失去所持权限点（直授被收回）→ 事务内复查拒绝、零变更。
func TestReplaceUserPermissionsTxRecheckClosesTOCTOU(t *testing.T) {
	setupRoles(t)
	super := ensureSuperRole(t)
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())

	// 操作者 601 非 super，仅经直授持有 p1（目标 602 无直授）
	p1 := seedDirectPermission(t, "toctou")
	svc := new(Service)
	_, err := dao.NewRbacUserRole().BindFirstOrCreate(ctx, 603, super.ID)
	require.NoError(t, err)
	require.NoError(t, svc.ReplaceUserPermissions(ctx, 603, 601, []uint{p1.ID}))

	// 窗口注入：预检通过后、事务执行前，操作者的 p1 直授被收回
	beforeReplaceUserPermissionsTxHook = func() {
		require.NoError(t, db.Where("user_id = ? AND permission_id = ?", 601, p1.ID).
			Delete(&model.RbacUserPermission{}).Error)
	}
	t.Cleanup(func() { beforeReplaceUserPermissionsTxHook = nil })

	// 预检时 601 持有 p1 放行；事务内 601 已不持有 → 授予范围拒绝
	assertServiceCode(t, svc.ReplaceUserPermissions(ctx, 601, 602, []uint{p1.ID}), ecode.AuthorizationExceedsActor.Code())

	var cnt int64
	require.NoError(t, db.Model(&model.RbacUserPermission{}).Where("user_id = ?", 602).Count(&cnt).Error)
	assert.Zero(t, cnt, "拒绝时零变更")
}

// TestReplacePrecheckRejectsWhatOnlyTxGuarded 预检与事务内守卫出自同一判定：
// 只触存在性、不触任何授权边界的请求（super 操作者提交不存在的角色/菜单/权限点
// ——授予范围对 super 不设限），预检即以同一业务码拒绝，事务执行前的注入缝不被
// 触达——存在性不再只在事务内判定。
func TestReplacePrecheckRejectsWhatOnlyTxGuarded(t *testing.T) {
	setupRoles(t)
	bindSuper(t, 603)
	ctx := context.Background()
	svc := new(Service)
	role, err := svc.Create(ctx, &CreateRequest{Title: "svc-roles-existence", State: 1, DataScope: 1})
	require.NoError(t, err)

	entered := map[string]bool{}
	beforeReplaceUserRolesTxHook = func() { entered["用户-角色"] = true }
	beforeReplaceAuthorizationTxHook = func() { entered["角色授权"] = true }
	beforeReplaceUserPermissionsTxHook = func() { entered["用户直授"] = true }
	t.Cleanup(func() {
		beforeReplaceUserRolesTxHook, beforeReplaceAuthorizationTxHook, beforeReplaceUserPermissionsTxHook = nil, nil, nil
	})

	assertServiceCode(t, svc.ReplaceUserRoles(ctx, 603, 601, []uint{99999}), ecode.RolesNotFound.Code())
	assertServiceCode(t, svc.ReplaceAuthorization(ctx, 603, role.ID,
		&AuthorizationSnapshot{MenuIDs: []uint{99999}}), ecode.MenusNotFound.Code())
	assertServiceCode(t, svc.ReplaceUserPermissions(ctx, 603, 601, []uint{99999}), ecode.PermissionsNotFound.Code())
	assert.Empty(t, entered, "预检即拒（与事务内同一判定、同一业务码）：三个面均不进事务")
}

// TestReplaceAuthorizationTxRecheckClosesTOCTOU 预检与事务之间的窗口：预检放行
// 后、事务执行前状态变化（操作者失去所持权限点 / 目标角色被删 / 目标角色被改名
// 为保留角色 super）→ 事务内复判拒绝、零变更（菜单绑定与权限点绑定两表均不动）。
func TestReplaceAuthorizationTxRecheckClosesTOCTOU(t *testing.T) {
	setupRoles(t)
	ensureSuperRole(t)
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	svc := new(Service)

	authorizationRows := func(t *testing.T, roleID uint) (menus, permissions int64) {
		t.Helper()
		require.NoError(t, db.Model(&model.RoleMenu{}).Where("role_id = ?", roleID).Count(&menus).Error)
		require.NoError(t, db.Model(&model.RolePermission{}).Where("role_id = ?", roleID).Count(&permissions).Error)
		return
	}

	t.Run("操作者失去所持权限点", func(t *testing.T) {
		// 操作者 601：非 super，经角色只持有 p1；目标角色无授权。请求给目标授 p1
		// ——预检时 p1 在操作者持有集内，放行。
		p1 := seedDirectPermission(t, "authz-toctou")
		holder, err := svc.Create(ctx, &CreateRequest{Title: "svc-roles-holder", State: 1, DataScope: 1})
		require.NoError(t, err)
		target, err := svc.Create(ctx, &CreateRequest{Title: "svc-roles-target", State: 1, DataScope: 1})
		require.NoError(t, err)
		require.NoError(t, db.Create(&model.RolePermission{RoleID: holder.ID, PermissionID: p1.ID}).Error)
		require.NoError(t, db.Create(&model.RbacUserRole{UserID: 601, RoleID: holder.ID}).Error)

		entered := false
		beforeReplaceAuthorizationTxHook = func() {
			entered = true
			// 窗口注入：预检通过后、事务执行前，操作者的 p1 持有被收回
			require.NoError(t, db.Where("role_id = ? AND permission_id = ?", holder.ID, p1.ID).
				Delete(&model.RolePermission{}).Error)
		}
		t.Cleanup(func() { beforeReplaceAuthorizationTxHook = nil })

		// 预检时 601 持有 p1 放行；事务内 601 已不持有 → 授予范围拒绝
		assertServiceCode(t, svc.ReplaceAuthorization(ctx, 601, target.ID,
			&AuthorizationSnapshot{PermissionIDs: []uint{p1.ID}}), ecode.AuthorizationExceedsActor.Code())
		assert.True(t, entered, "预检放行后进入事务（拒绝来自事务内复判）")
		menus, permissions := authorizationRows(t, target.ID)
		assert.Zero(t, menus, "拒绝时菜单绑定零变更")
		assert.Zero(t, permissions, "拒绝时权限点绑定零变更")
	})

	t.Run("目标角色被删除", func(t *testing.T) {
		// 预检时目标角色在；窗口内被软删 → 事务内按不存在拒绝
		target, err := svc.Create(ctx, &CreateRequest{Title: "svc-roles-target-gone", State: 1, DataScope: 1})
		require.NoError(t, err)

		entered := false
		beforeReplaceAuthorizationTxHook = func() {
			entered = true
			require.NoError(t, db.Delete(&model.Role{}, target.ID).Error)
		}
		t.Cleanup(func() { beforeReplaceAuthorizationTxHook = nil })

		assertServiceCode(t, svc.ReplaceAuthorization(ctx, 601, target.ID, &AuthorizationSnapshot{}),
			ecode.RolesNotFound.Code())
		assert.True(t, entered, "预检放行后进入事务（拒绝来自事务内复判）")
		menus, permissions := authorizationRows(t, target.ID)
		assert.Zero(t, menus, "拒绝时菜单绑定零变更")
		assert.Zero(t, permissions, "拒绝时权限点绑定零变更")
	})

	t.Run("目标角色被改名为保留角色", func(t *testing.T) {
		// 预检时目标角色是普通角色；窗口内被改名为保留角色 super → 事务内按
		// 保留角色受保护拒绝。标题唯一（保留名占用唯一索引）：改名前先移除既有
		// super 行
		target, err := svc.Create(ctx, &CreateRequest{Title: "svc-roles-target-retitle", State: 1, DataScope: 1})
		require.NoError(t, err)

		entered := false
		beforeReplaceAuthorizationTxHook = func() {
			entered = true
			// 窗口注入：预检通过后、事务执行前，目标角色被改名为保留角色
			require.NoError(t, db.Exec("DELETE FROM roles WHERE title = ?", core.RoleSuper).Error)
			require.NoError(t, db.Model(&model.Role{}).Where("id = ?", target.ID).
				Update("title", core.RoleSuper).Error)
		}
		t.Cleanup(func() {
			beforeReplaceAuthorizationTxHook = nil
			// 改名后的行不再命中 svc-roles- 前缀清理：按行移除并恢复保留角色行
			db.Exec("DELETE FROM roles WHERE id = ?", target.ID)
			ensureSuperRole(t)
		})

		// 预检时目标角色普通放行；事务内标题已是保留角色 → 受保护拒绝
		assertServiceCode(t, svc.ReplaceAuthorization(ctx, 601, target.ID, &AuthorizationSnapshot{}),
			ecode.RoleSuperProtected.Code())
		assert.True(t, entered, "预检放行后进入事务（拒绝来自事务内复判）")
		menus, permissions := authorizationRows(t, target.ID)
		assert.Zero(t, menus, "拒绝时菜单绑定零变更")
		assert.Zero(t, permissions, "拒绝时权限点绑定零变更")
	})
}
