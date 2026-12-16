package dao

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
)

// 授权边界用例的用户与角色名（自建种子，用例前后清理）。
const (
	superTitle            = "super" // 保留角色名（本包不得 import core，用字面量）
	superHolderUser       = 1       // super 持有人
	lowOnlyUser           = 2       // 仅持 low
	noRoleUser            = 3       // 无绑定
	secondSuperHolderUser = 4       // 第二位 super 持有人（使 1 不是最后持有人）
	boundaryTitlePre      = "boundary-"
)

// boundaryRoles 种子角色 id。
type boundaryRoles struct {
	super, high, low uint
}

// seedBoundary 自建五表 + 种子：保留角色 super（启用，幂等）与启用角色
// high/low；用户 1、4=super 持有人（两位——最后持有人守卫不抢先），用户 2=
// 仅 low、用户 3=无绑定。
// 包级 TestMain 不跑模块迁移与 super 种子，表结构与保留角色按 model 自建。
func seedBoundary(t *testing.T) boundaryRoles {
	t.Helper()
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{},
		&model.RbacUserPermission{}))

	cleanup := func() {
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id IN (?, ?, ?, ?)", superHolderUser, lowOnlyUser, noRoleUser, secondSuperHolderUser)
		db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title LIKE ?)", boundaryTitlePre+"%")
		db.Exec("DELETE FROM roles WHERE title LIKE ?", boundaryTitlePre+"%")
	}
	cleanup()
	t.Cleanup(cleanup)

	super := &model.Role{Title: superTitle, State: 1, DataScope: 1}
	require.NoError(t, db.Where("title = ?", superTitle).
		Assign(model.Role{State: 1, DataScope: 1}).FirstOrCreate(super).Error)
	high := &model.Role{Title: boundaryTitlePre + "high", State: 1}
	low := &model.Role{Title: boundaryTitlePre + "low", State: 1}
	require.NoError(t, NewRole().Create(ctx, high))
	require.NoError(t, NewRole().Create(ctx, low))
	require.NoError(t, NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{
		{UserID: superHolderUser, RoleID: super.ID},
		{UserID: secondSuperHolderUser, RoleID: super.ID},
		{UserID: lowOnlyUser, RoleID: low.ID},
	}))
	return boundaryRoles{super: super.ID, high: high.ID, low: low.ID}
}

// TestAddedIDsAndFirstNotIn 纯函数：请求集 − 现状集（去重保序）；首个未持有项。
func TestAddedIDsAndFirstNotIn(t *testing.T) {
	assert.Equal(t, []uint{3}, AddedIDs([]uint{1, 2}, []uint{2, 3, 3}), "请求集 − 现状集，重复请求去重")
	assert.Equal(t, []uint{4, 3}, AddedIDs([]uint{1}, []uint{4, 3}), "按请求顺序保序")
	assert.Empty(t, AddedIDs([]uint{1}, []uint{1}), "全部已持有 → 空")
	assert.Empty(t, AddedIDs(nil, nil))

	id, hit := FirstNotIn([]uint{3, 4}, []uint{1, 3})
	assert.True(t, hit)
	assert.Equal(t, uint(4), id)

	_, hit = FirstNotIn([]uint{3}, []uint{1, 3})
	assert.False(t, hit)
	_, hit = FirstNotIn(nil, nil)
	assert.False(t, hit)
}

// TestTxRolesOfUserHeldOnlyActive 持有集口径 = 有效绑定 + 启用角色：停用角色
// 与软删绑定均不计入；现状集只看绑定有效性（授权范围按「新增」判定）。
// 非事务读与事务读同口径；super 判定按同一有效持有口径。
func TestTxRolesOfUserHeldOnlyActive(t *testing.T) {
	r := seedBoundary(t)
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())

	// 用户 3：持 low（启用）；另持已停用角色；对 super 的绑定已软删
	disabled := &model.Role{Title: boundaryTitlePre + "disabled", State: 1}
	require.NoError(t, NewRole().Create(ctx, disabled))
	require.NoError(t, NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{
		{UserID: noRoleUser, RoleID: r.low},
		{UserID: noRoleUser, RoleID: disabled.ID},
		{UserID: noRoleUser, RoleID: r.super},
	}))
	require.NoError(t, db.Model(&model.Role{}).Where("id = ?", disabled.ID).Update("state", 0).Error)
	require.NoError(t, db.Where("user_id = ? AND role_id = ?", noRoleUser, r.super).
		Delete(&model.RbacUserRole{}).Error)

	held, err := txRolesOfUserHeld(db.WithContext(ctx), noRoleUser)
	require.NoError(t, err)
	assert.Equal(t, []uint{r.low}, held, "停用角色与软删绑定不计入持有集")

	current, err := txCurrentRoleIDs(db.WithContext(ctx), noRoleUser)
	require.NoError(t, err)
	assert.ElementsMatch(t, []uint{r.low, disabled.ID}, current, "现状集=有效绑定，不看角色启停")

	held, err = NewRbacUserRole().RolesOfUserHeld(ctx, noRoleUser)
	require.NoError(t, err)
	assert.Equal(t, []uint{r.low}, held)
	current, err = NewRbacUserRole().RoleIDsOfUser(ctx, noRoleUser)
	require.NoError(t, err)
	assert.ElementsMatch(t, []uint{r.low, disabled.ID}, current)

	isSuper, err := txIsSuper(db.WithContext(ctx), superHolderUser, r.super)
	require.NoError(t, err)
	assert.True(t, isSuper, "启用保留角色 + 有效绑定 = 有效 super")
	isSuper, err = txIsSuper(db.WithContext(ctx), noRoleUser, r.super)
	require.NoError(t, err)
	assert.False(t, isSuper, "软删绑定不是有效持有")
	isSuper, err = txIsSuper(db.WithContext(ctx), superHolderUser, 0)
	require.NoError(t, err)
	assert.False(t, isSuper, "superRoleID<=0 恒否")

	id, err := txSuperRoleID(db.WithContext(ctx), superTitle)
	require.NoError(t, err)
	assert.Equal(t, r.super, id)
	id, err = txSuperRoleID(db.WithContext(ctx), boundaryTitlePre+"missing")
	require.NoError(t, err)
	assert.Zero(t, id, "保留角色不存在返回 0")

	isSuper, err = NewRbacUserRole().IsSuper(ctx, superHolderUser, superTitle)
	require.NoError(t, err)
	assert.True(t, isSuper)
	isSuper, err = NewRbacUserRole().IsSuper(ctx, lowOnlyUser, superTitle)
	require.NoError(t, err)
	assert.False(t, isSuper)
}

// TestTxPermissionIDsOfUserHeldIgnoresPermissionState 经角色路径的权限点集
// （直授分支另见 TestTxPermissionIDsOfUserHeldIncludesDirectGrants）：不看权限点
// 启停；停用角色、软删绑定与软删关联不计入；多角色共享权限点去重；未持有
// 角色的权限点不计入。
func TestTxPermissionIDsOfUserHeldIgnoresPermissionState(t *testing.T) {
	r := seedBoundary(t)
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())

	on := &model.Permission{Type: attr.PermissionTypeAPI, Title: boundaryTitlePre + "on", Method: "GET", Path: "/admin/rbac/boundary/on", State: 1}
	off := &model.Permission{Type: attr.PermissionTypeAPI, Title: boundaryTitlePre + "off", Method: "GET", Path: "/admin/rbac/boundary/off", State: 0}
	other := &model.Permission{Type: attr.PermissionTypeAPI, Title: boundaryTitlePre + "other", Method: "GET", Path: "/admin/rbac/boundary/other", State: 1}
	require.NoError(t, NewPermission().Create(ctx, on))
	require.NoError(t, NewPermission().Create(ctx, off))
	require.NoError(t, NewPermission().Create(ctx, other))
	t.Cleanup(func() {
		db.Exec("DELETE FROM permissions WHERE title LIKE ?", boundaryTitlePre+"%")
	})

	// 用户 2 持 low 与 low2（两角色共享 on）：low → on + off；high → other（未持有）
	low2 := &model.Role{Title: boundaryTitlePre + "low2", State: 1}
	require.NoError(t, NewRole().Create(ctx, low2))
	require.NoError(t, NewRolePermission().Creates(ctx, []*model.RolePermission{
		{RoleID: r.low, PermissionID: on.ID},
		{RoleID: r.low, PermissionID: off.ID},
		{RoleID: low2.ID, PermissionID: on.ID},
		{RoleID: r.high, PermissionID: other.ID},
	}))
	require.NoError(t, NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{{UserID: lowOnlyUser, RoleID: low2.ID}}))

	ids, err := txPermissionIDsOfUserHeld(db.WithContext(ctx), lowOnlyUser)
	require.NoError(t, err)
	assert.ElementsMatch(t, []uint{on.ID, off.ID}, ids, "不看权限点启停；共享权限点去重；未持有角色不计")

	ids, err = txPermissionIDsOfUserHeld(db.WithContext(ctx), noRoleUser)
	require.NoError(t, err)
	assert.Empty(t, ids, "无绑定用户为空集")
}

// assertPrecheckMatchesGuarded 同一请求分别经非事务预检与事务守卫，断言两者都
// 返回指定业务码——两面出自同一判定函数的凭证。
func assertPrecheckMatchesGuarded(t *testing.T, want int, precheck, guarded func() error) {
	t.Helper()
	assertBizCode(t, precheck(), want)
	assertBizCode(t, guarded(), want)
}

// TestReplaceVerdictPrecheckMatchesGuarded 三个替换面的预检与事务守卫出自同一
// 判定：同一组越界请求，Precheck（非事务、不加锁）与 Guarded（事务、行锁）返回
// 同一业务码——预检不再比事务宽松（存在性、菜单入口不变量等规则预检同样拒），
// 规则序两者一致（靠前的规则先判）。Guarded 被拒时零变更。
func TestReplaceVerdictPrecheckMatchesGuarded(t *testing.T) {
	ctx := context.Background()

	t.Run("用户-角色替换", func(t *testing.T) {
		r := seedBoundary(t)
		bind := NewRbacUserRole()
		cases := []struct {
			name          string
			actor, target uint
			roleIDs       []uint
			want          int
		}{
			{"非super授super拒绝", lowOnlyUser, noRoleUser, []uint{r.super}, ecode.RoleSuperPrivilegeRequired.Code()},
			{"非super改super持有人角色集拒绝", lowOnlyUser, superHolderUser, []uint{r.high}, ecode.RoleSuperPrivilegeRequired.Code()},
			{"持有人自摘super拒绝", superHolderUser, superHolderUser, []uint{r.high}, ecode.RoleSelfSuperRevokeDenied.Code()},
			{"非super授未持有角色拒绝", lowOnlyUser, noRoleUser, []uint{r.high}, ecode.RoleGrantExceedsActor.Code()},
			{"授予范围先于存在性", lowOnlyUser, noRoleUser, []uint{99999}, ecode.RoleGrantExceedsActor.Code()},
			{"super授不存在的角色拒绝", superHolderUser, noRoleUser, []uint{99999}, ecode.RolesNotFound.Code()},
		}
		for _, c := range cases {
			assertPrecheckMatchesGuarded(t, c.want,
				func() error { return bind.PrecheckReplaceUserRoles(ctx, c.actor, c.target, c.roleIDs, superTitle) },
				func() error { return bind.ReplaceUserRoles(ctx, c.actor, c.target, c.roleIDs, superTitle) })
		}
		// 收回第二位持有人后 1 成唯一持有人：同一请求改判最后持有人（规则序最前）
		db, _ := global.Database().Get(DBName())
		require.NoError(t, db.Where("user_id = ?", secondSuperHolderUser).Delete(&model.RbacUserRole{}).Error)
		assertPrecheckMatchesGuarded(t, ecode.SuperHolderProtected.Code(),
			func() error {
				return bind.PrecheckReplaceUserRoles(ctx, lowOnlyUser, superHolderUser, []uint{r.high}, superTitle)
			},
			func() error {
				return bind.ReplaceUserRoles(ctx, lowOnlyUser, superHolderUser, []uint{r.high}, superTitle)
			})

		assert.Empty(t, roleIDsOfUser(t, noRoleUser), "拒绝时零变更")
		assert.Equal(t, []uint{r.super}, roleIDsOfUser(t, superHolderUser), "拒绝时零变更")
		assert.Equal(t, []uint{r.low}, roleIDsOfUser(t, lowOnlyUser), "拒绝时零变更")
	})

	t.Run("角色授权替换", func(t *testing.T) {
		s := seedAuthorization(t)
		authz := NewRoleAuthorization()
		cases := []struct {
			name                   string
			actor, role            uint
			menuIDs, permissionIDs []uint
			want                   int
		}{
			{"角色不存在", superHolderUser, 99999, []uint{s.dir}, []uint{s.permX}, ecode.RolesNotFound.Code()},
			{"保留角色受保护", superHolderUser, s.super, []uint{s.dir}, []uint{s.permX}, ecode.RoleSuperProtected.Code()},
			{"非super新增未持有权限点拒绝", lowOnlyUser, s.role, []uint{s.dir}, []uint{s.permX, s.permY}, ecode.AuthorizationExceedsActor.Code()},
			{"授予范围先于菜单存在性", lowOnlyUser, s.role, []uint{99999}, []uint{s.permY}, ecode.AuthorizationExceedsActor.Code()},
			{"菜单不存在", superHolderUser, s.role, []uint{s.dir, 99999}, []uint{s.permX}, ecode.MenusNotFound.Code()},
			{"菜单存在性先于入口不变量", superHolderUser, s.role, []uint{s.page, 99999}, []uint{s.permX}, ecode.MenusNotFound.Code()},
			{"页面缺入口权限点", superHolderUser, s.role, []uint{s.page}, []uint{s.permX}, ecode.MenuEntryPermissionRequired.Code()},
			{"入口不变量先于权限点存在性", superHolderUser, s.role, []uint{s.page}, []uint{s.permX, 99999}, ecode.MenuEntryPermissionRequired.Code()},
			{"权限点不存在", superHolderUser, s.role, []uint{s.dir}, []uint{s.permX, 99999}, ecode.PermissionsNotFound.Code()},
		}
		for _, c := range cases {
			assertPrecheckMatchesGuarded(t, c.want,
				func() error {
					return authz.PrecheckReplaceAuthorization(ctx, c.actor, c.role, c.menuIDs, c.permissionIDs, superTitle)
				},
				func() error {
					return authz.ReplaceAuthorizationGuarded(ctx, c.actor, c.role, c.menuIDs, c.permissionIDs, superTitle)
				})
		}
		assert.Empty(t, menuIDsOfRole(t, s.role), "拒绝时零变更")
		assert.Empty(t, permissionIDsOfRole(t, s.role), "拒绝时零变更")
	})

	t.Run("用户直授权限替换", func(t *testing.T) {
		s := seedDirectGrant(t)
		grant := NewRbacUserPermission()
		cases := []struct {
			name          string
			actor, target uint
			permissionIDs []uint
			want          int
		}{
			{"非super触碰super持有人拒绝", lowOnlyUser, superHolderUser, []uint{s.held}, ecode.RoleSuperPrivilegeRequired.Code()},
			{"授予范围先于存在性", lowOnlyUser, noRoleUser, []uint{s.free, 99999}, ecode.AuthorizationExceedsActor.Code()},
			{"权限点不存在", superHolderUser, noRoleUser, []uint{s.held, 99999}, ecode.PermissionsNotFound.Code()},
		}
		for _, c := range cases {
			assertPrecheckMatchesGuarded(t, c.want,
				func() error {
					return grant.PrecheckReplaceUserPermissions(ctx, c.actor, c.target, c.permissionIDs, superTitle)
				},
				func() error {
					return grant.ReplaceUserPermissionsGuarded(ctx, c.actor, c.target, c.permissionIDs, superTitle)
				})
		}
		assert.Empty(t, directGrantIDsOfUser(t, noRoleUser), "拒绝时零变更")
		assert.Empty(t, directGrantIDsOfUser(t, superHolderUser), "拒绝时零变更")
	})
}
