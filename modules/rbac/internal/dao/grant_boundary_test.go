package dao

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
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

// seedBoundary 自建四表 + 种子：保留角色 super（启用，幂等）与启用角色
// high/low；用户 1、4=super 持有人（两位——最后持有人守卫不抢先），用户 2=
// 仅 low、用户 3=无绑定。
// 包级 TestMain 不跑模块迁移与 super 种子，表结构与保留角色按 model 自建。
func seedBoundary(t *testing.T) boundaryRoles {
	t.Helper()
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{}))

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
// （直接授权表接入前只含角色路径）：不看权限点启停；停用角色、软删绑定与
// 软删关联不计入；多角色共享权限点去重；未持有角色的权限点不计入。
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
