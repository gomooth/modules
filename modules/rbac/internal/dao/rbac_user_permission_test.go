package dao

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gomooth/xerror"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
)

// 直授用例的权限点名前缀（用例前后按前缀清理）。
const directTitlePre = "direct-"

// directSeed 直授用例种子：复用授权边界种子（保留角色 super；用户 1、4=super
// 持有人、用户 2=仅持 low、用户 3=无绑定），另建权限点 held（用户 2 经角色 low
// 持有）、free（无人持有）；low=承载 held 的角色 id。
type directSeed struct {
	held, free uint
	low        uint
}

// seedDirectGrant 自建表 + 种子；非 super 操作者（用户 2）只持有权限点 held。
func seedDirectGrant(t *testing.T) directSeed {
	t.Helper()
	r := seedBoundary(t)
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())

	cleanup := func() {
		db.Exec("DELETE FROM rbac_user_permissions WHERE user_id IN (?, ?, ?, ?)",
			superHolderUser, lowOnlyUser, noRoleUser, secondSuperHolderUser)
		db.Exec("DELETE FROM role_permissions WHERE permission_id IN (SELECT id FROM permissions WHERE title LIKE ?)", directTitlePre+"%")
		db.Exec("DELETE FROM permissions WHERE title LIKE ?", directTitlePre+"%")
	}
	cleanup()
	t.Cleanup(cleanup)

	held := &model.Permission{Type: attr.PermissionTypeAPI, Title: directTitlePre + "held", Method: "GET", Path: "/admin/rbac/direct/held", State: 1}
	free := &model.Permission{Type: attr.PermissionTypeAPI, Title: directTitlePre + "free", Method: "GET", Path: "/admin/rbac/direct/free", State: 1}
	require.NoError(t, NewPermission().Create(ctx, held))
	require.NoError(t, NewPermission().Create(ctx, free))
	// 用户 2 经角色 low 只持有 held
	require.NoError(t, NewRolePermission().Creates(ctx, []*model.RolePermission{
		{RoleID: r.low, PermissionID: held.ID},
	}))
	return directSeed{held: held.ID, free: free.ID, low: r.low}
}

// directGrantIDsOfUser 直授表有效行的独立口径（升序；不经被测读路径）。
func directGrantIDsOfUser(t *testing.T, userID uint) []uint {
	t.Helper()
	db, _ := global.Database().Get(DBName())
	var ids []uint
	require.NoError(t, db.Model(&model.RbacUserPermission{}).Where("user_id = ?", userID).
		Order("permission_id ASC").Pluck("permission_id", &ids).Error)
	return ids
}

// TestReplaceUserPermissionsGuarded 用户直授权限全量替换的守卫边界。种子：
// 用户 1/4=super 持有人、用户 2=仅持 held、用户 3=无绑定；权限点 held、free。
func TestReplaceUserPermissionsGuarded(t *testing.T) {
	ctx := context.Background()
	grant := NewRbacUserPermission()

	t.Run("A_非super新增未持有拒绝", func(t *testing.T) {
		s := seedDirectGrant(t)
		assertBizCode(t, grant.ReplaceUserPermissionsGuarded(ctx, lowOnlyUser, noRoleUser, []uint{s.free}, superTitle),
			ecode.AuthorizationExceedsActor.Code())
		assert.Empty(t, directGrantIDsOfUser(t, noRoleUser), "拒绝时零变更")
	})

	t.Run("B_非super收回未持有放行", func(t *testing.T) {
		s := seedDirectGrant(t)
		// super 给 3 直授 [held, free]；用户 2（不持有 free）提交 [held]：收回 free、不新增
		require.NoError(t, grant.ReplaceUserPermissionsGuarded(ctx, superHolderUser, noRoleUser, []uint{s.held, s.free}, superTitle))
		require.NoError(t, grant.ReplaceUserPermissionsGuarded(ctx, lowOnlyUser, noRoleUser, []uint{s.held}, superTitle))
		assert.Equal(t, []uint{s.held}, directGrantIDsOfUser(t, noRoleUser), "收回不受持有集约束")

		// 全部收回亦放行
		require.NoError(t, grant.ReplaceUserPermissionsGuarded(ctx, lowOnlyUser, noRoleUser, nil, superTitle))
		assert.Empty(t, directGrantIDsOfUser(t, noRoleUser))
	})

	t.Run("C_目标持super非super拒绝", func(t *testing.T) {
		s := seedDirectGrant(t)
		require.NoError(t, grant.ReplaceUserPermissionsGuarded(ctx, superHolderUser, secondSuperHolderUser, []uint{s.held}, superTitle))
		// 追加自己持有的权限点也拒；纯收回也拒
		assertBizCode(t, grant.ReplaceUserPermissionsGuarded(ctx, lowOnlyUser, secondSuperHolderUser, []uint{s.held}, superTitle),
			ecode.RoleSuperPrivilegeRequired.Code())
		assertBizCode(t, grant.ReplaceUserPermissionsGuarded(ctx, lowOnlyUser, secondSuperHolderUser, nil, superTitle),
			ecode.RoleSuperPrivilegeRequired.Code())
		assert.Equal(t, []uint{s.held}, directGrantIDsOfUser(t, secondSuperHolderUser), "拒绝时零变更")
	})

	t.Run("D_super放行", func(t *testing.T) {
		s := seedDirectGrant(t)
		// 乱序提交：回读升序
		require.NoError(t, grant.ReplaceUserPermissionsGuarded(ctx, superHolderUser, noRoleUser, []uint{s.free, s.held}, superTitle))
		got, err := grant.PermissionIDsOfUser(ctx, noRoleUser)
		require.NoError(t, err)
		assert.Equal(t, []uint{s.held, s.free}, got, "直授集按权限点 id 升序")

		// super 给 super 持有人直授放行
		require.NoError(t, grant.ReplaceUserPermissionsGuarded(ctx, superHolderUser, secondSuperHolderUser, []uint{s.held}, superTitle))
		assert.Equal(t, []uint{s.held}, directGrantIDsOfUser(t, secondSuperHolderUser))
	})

	t.Run("E_权限点不存在拒绝", func(t *testing.T) {
		s := seedDirectGrant(t)
		assertBizCode(t, grant.ReplaceUserPermissionsGuarded(ctx, superHolderUser, noRoleUser, []uint{s.held, 99999}, superTitle),
			ecode.PermissionsNotFound.Code())
		assert.Empty(t, directGrantIDsOfUser(t, noRoleUser), "拒绝时零变更")

		// 软删权限点视同不存在
		deleted := &model.Permission{Type: attr.PermissionTypeAPI, Title: directTitlePre + "deleted", Method: "GET", Path: "/admin/rbac/direct/deleted", State: 1}
		require.NoError(t, NewPermission().Create(ctx, deleted))
		_, err := NewPermission().Delete(ctx, deleted.ID)
		require.NoError(t, err)
		assertBizCode(t, grant.ReplaceUserPermissionsGuarded(ctx, superHolderUser, noRoleUser, []uint{deleted.ID}, superTitle),
			ecode.PermissionsNotFound.Code())
		assert.Empty(t, directGrantIDsOfUser(t, noRoleUser), "拒绝时零变更")
	})

	t.Run("F_拒绝时直授表零变更", func(t *testing.T) {
		s := seedDirectGrant(t)
		require.NoError(t, grant.ReplaceUserPermissionsGuarded(ctx, superHolderUser, noRoleUser, []uint{s.held}, superTitle))
		// 授予范围拒绝：请求同时收回 held、新增 free——被拒则表不变
		assertBizCode(t, grant.ReplaceUserPermissionsGuarded(ctx, lowOnlyUser, noRoleUser, []uint{s.free}, superTitle),
			ecode.AuthorizationExceedsActor.Code())
		// 存在性拒绝：请求同时收回 held、新增不存在的权限点——被拒则表不变
		assertBizCode(t, grant.ReplaceUserPermissionsGuarded(ctx, superHolderUser, noRoleUser, []uint{s.free, 99999}, superTitle),
			ecode.PermissionsNotFound.Code())
		assert.Equal(t, []uint{s.held}, directGrantIDsOfUser(t, noRoleUser), "拒绝时直授表不变")
	})

	t.Run("非super新增自己持有放行", func(t *testing.T) {
		s := seedDirectGrant(t)
		// 经角色路径持有 held → 给 3 直授 held 放行
		require.NoError(t, grant.ReplaceUserPermissionsGuarded(ctx, lowOnlyUser, noRoleUser, []uint{s.held}, superTitle))
		assert.Equal(t, []uint{s.held}, directGrantIDsOfUser(t, noRoleUser))

		// 经直授持有：super 给 2 直授 free 后，2 可把 free 直授给他人
		require.NoError(t, grant.ReplaceUserPermissionsGuarded(ctx, superHolderUser, lowOnlyUser, []uint{s.free}, superTitle))
		require.NoError(t, grant.ReplaceUserPermissionsGuarded(ctx, lowOnlyUser, noRoleUser, []uint{s.held, s.free}, superTitle))
		assert.Equal(t, []uint{s.held, s.free}, directGrantIDsOfUser(t, noRoleUser))
	})

	t.Run("非super给自己直授未持有拒绝", func(t *testing.T) {
		s := seedDirectGrant(t)
		assertBizCode(t, grant.ReplaceUserPermissionsGuarded(ctx, lowOnlyUser, lowOnlyUser, []uint{s.held, s.free}, superTitle),
			ecode.AuthorizationExceedsActor.Code())
		assert.Empty(t, directGrantIDsOfUser(t, lowOnlyUser), "拒绝时零变更")
	})

	t.Run("收回与新增混合仍拒", func(t *testing.T) {
		s := seedDirectGrant(t)
		require.NoError(t, grant.ReplaceUserPermissionsGuarded(ctx, superHolderUser, noRoleUser, []uint{s.held}, superTitle))
		// [held] → [free]：free 为新增且未持有
		assertBizCode(t, grant.ReplaceUserPermissionsGuarded(ctx, lowOnlyUser, noRoleUser, []uint{s.free}, superTitle),
			ecode.AuthorizationExceedsActor.Code())
		assert.Equal(t, []uint{s.held}, directGrantIDsOfUser(t, noRoleUser), "拒绝时零变更（收回部分也不生效）")
	})

	t.Run("规则序_靠前的先判", func(t *testing.T) {
		s := seedDirectGrant(t)
		// 目标持 super（101024）先于授予范围（101025）与存在性（101003）
		assertBizCode(t, grant.ReplaceUserPermissionsGuarded(ctx, lowOnlyUser, superHolderUser, []uint{s.free, 99999}, superTitle),
			ecode.RoleSuperPrivilegeRequired.Code())
		// 授予范围（101025）先于存在性（101003）
		assertBizCode(t, grant.ReplaceUserPermissionsGuarded(ctx, lowOnlyUser, noRoleUser, []uint{s.free, 99999}, superTitle),
			ecode.AuthorizationExceedsActor.Code())
		assertBizCode(t, grant.ReplaceUserPermissionsGuarded(ctx, superHolderUser, noRoleUser, []uint{s.free, 99999}, superTitle),
			ecode.PermissionsNotFound.Code())
		assert.Empty(t, directGrantIDsOfUser(t, noRoleUser))
		assert.Empty(t, directGrantIDsOfUser(t, superHolderUser))
	})

	t.Run("差集替换与软删行复活", func(t *testing.T) {
		s := seedDirectGrant(t)
		require.NoError(t, grant.ReplaceUserPermissionsGuarded(ctx, superHolderUser, noRoleUser, []uint{s.held, s.free}, superTitle))
		// 收回 free
		require.NoError(t, grant.ReplaceUserPermissionsGuarded(ctx, superHolderUser, noRoleUser, []uint{s.held}, superTitle))
		assert.Equal(t, []uint{s.held}, directGrantIDsOfUser(t, noRoleUser), "差集：free 收回")
		// 再授回 free：软删行复活而非新建（唯一索引下重建必撞）
		require.NoError(t, grant.ReplaceUserPermissionsGuarded(ctx, superHolderUser, noRoleUser, []uint{s.held, s.free}, superTitle))
		db, _ := global.Database().Get(DBName())
		var rows int64
		require.NoError(t, db.Unscoped().Model(&model.RbacUserPermission{}).Where("user_id = ?", noRoleUser).Count(&rows).Error)
		assert.Equal(t, int64(2), rows, "复活而非新建（含软删的行数不变）")
		assert.Equal(t, []uint{s.held, s.free}, directGrantIDsOfUser(t, noRoleUser))
	})

	t.Run("重复id不误报不存在", func(t *testing.T) {
		s := seedDirectGrant(t)
		require.NoError(t, grant.ReplaceUserPermissionsGuarded(ctx, superHolderUser, noRoleUser, []uint{s.held, s.held}, superTitle))
		assert.Equal(t, []uint{s.held}, directGrantIDsOfUser(t, noRoleUser))
	})

	t.Run("停用权限点可直授但不参与授权", func(t *testing.T) {
		s := seedDirectGrant(t)
		// 存在性不看启停（与角色授权同口径）；授权判定另按启用口径
		off := &model.Permission{Type: attr.PermissionTypeAPI, Title: directTitlePre + "off", Method: "GET", Path: "/admin/rbac/direct/off", State: 0}
		require.NoError(t, NewPermission().Create(ctx, off))
		require.NoError(t, grant.ReplaceUserPermissionsGuarded(ctx, superHolderUser, noRoleUser, []uint{off.ID, s.held}, superTitle))
		assert.Equal(t, []uint{s.held, off.ID}, directGrantIDsOfUser(t, noRoleUser), "停用权限点可直授")
		perms, err := NewPermission().PermissionsOfUser(ctx, noRoleUser)
		require.NoError(t, err)
		assert.Equal(t, []uint{s.held}, permissionIDs(perms), "授权判定按启用口径：停用权限点不生效")
	})
}

// TestReplaceUserPermissionsFailDirections 边界读失败的落向是安全语义——只收紧
// 不放开：目标侧 super 判定出错按「持 super」论；操作者 super 判定出错按
// 「非 super」论；持有集读错按空集论；保留角色定位出错中止事务。故障经包级
// 注入缝模拟（仅测试设置）；每个子用例自持种子（注入前先验证无故障基线放行）。
func TestReplaceUserPermissionsFailDirections(t *testing.T) {
	ctx := context.Background()
	grant := NewRbacUserPermission()

	// baselineDirectGrant 无故障基线：用户 2 给 3 直授自己持有的 held 放行、
	// 清空放行；super 持有人给 3 直授任意权限点放行、清空放行。
	baselineDirectGrant := func(t *testing.T, s directSeed) {
		t.Helper()
		require.NoError(t, grant.ReplaceUserPermissionsGuarded(ctx, lowOnlyUser, noRoleUser, []uint{s.held}, superTitle))
		require.NoError(t, grant.ReplaceUserPermissionsGuarded(ctx, lowOnlyUser, noRoleUser, nil, superTitle))
		require.NoError(t, grant.ReplaceUserPermissionsGuarded(ctx, superHolderUser, noRoleUser, []uint{s.free}, superTitle))
		require.NoError(t, grant.ReplaceUserPermissionsGuarded(ctx, superHolderUser, noRoleUser, nil, superTitle))
		assert.Empty(t, directGrantIDsOfUser(t, noRoleUser))
	}

	t.Run("目标侧判定出错按持super论", func(t *testing.T) {
		s := seedDirectGrant(t)
		baselineDirectGrant(t, s)
		txFaultHook = func(_ *gorm.DB, read string, userID uint) error {
			if read == readIsSuper && userID == noRoleUser {
				return errors.New("injected: target is_super read failed")
			}
			return nil
		}
		t.Cleanup(func() { txFaultHook = nil })

		// 即便只直授自己持有的 held：按目标持 super 论 → 非 super 不得触碰
		assertBizCode(t, grant.ReplaceUserPermissionsGuarded(ctx, lowOnlyUser, noRoleUser, []uint{s.held}, superTitle),
			ecode.RoleSuperPrivilegeRequired.Code())
		assert.Empty(t, directGrantIDsOfUser(t, noRoleUser), "拒绝时零变更")
	})

	t.Run("操作者判定出错按非super论", func(t *testing.T) {
		s := seedDirectGrant(t)
		baselineDirectGrant(t, s)
		txFaultHook = func(_ *gorm.DB, read string, userID uint) error {
			if read == readIsSuper && userID == superHolderUser {
				return errors.New("injected: actor is_super read failed")
			}
			return nil
		}
		t.Cleanup(func() { txFaultHook = nil })

		// super 持有人经角色路径不持有任何权限点：按非 super 论 → 任何新增都越界
		assertBizCode(t, grant.ReplaceUserPermissionsGuarded(ctx, superHolderUser, noRoleUser, []uint{s.free}, superTitle),
			ecode.AuthorizationExceedsActor.Code())
		assert.Empty(t, directGrantIDsOfUser(t, noRoleUser), "拒绝时零变更")
	})

	t.Run("持有集读错按空集论", func(t *testing.T) {
		s := seedDirectGrant(t)
		baselineDirectGrant(t, s)
		txFaultHook = func(_ *gorm.DB, read string, userID uint) error {
			if read == readPermissionIDs && userID == lowOnlyUser {
				return errors.New("injected: permission_ids read failed")
			}
			return nil
		}
		t.Cleanup(func() { txFaultHook = nil })

		// 实际持有的 held 也按未持有拒绝
		assertBizCode(t, grant.ReplaceUserPermissionsGuarded(ctx, lowOnlyUser, noRoleUser, []uint{s.held}, superTitle),
			ecode.AuthorizationExceedsActor.Code())
		assert.Empty(t, directGrantIDsOfUser(t, noRoleUser), "拒绝时零变更")
		// 纯收回不受持有集影响：super 先直授，用户 2 清空放行
		require.NoError(t, grant.ReplaceUserPermissionsGuarded(ctx, superHolderUser, noRoleUser, []uint{s.free}, superTitle))
		require.NoError(t, grant.ReplaceUserPermissionsGuarded(ctx, lowOnlyUser, noRoleUser, nil, superTitle))
		assert.Empty(t, directGrantIDsOfUser(t, noRoleUser))
	})

	t.Run("保留角色定位出错中止事务", func(t *testing.T) {
		s := seedDirectGrant(t)
		baselineDirectGrant(t, s)
		txFaultHook = func(_ *gorm.DB, read string, _ uint) error {
			if read == readSuperRole {
				return errors.New("injected: super_role read failed")
			}
			return nil
		}
		t.Cleanup(func() { txFaultHook = nil })

		err := grant.ReplaceUserPermissionsGuarded(ctx, superHolderUser, noRoleUser, []uint{s.free}, superTitle)
		require.Error(t, err, "读错误上抛而非放行")
		assert.False(t, xerror.IsErrorCode(err, ecode.AuthorizationExceedsActor.Code()))
		assert.Empty(t, directGrantIDsOfUser(t, noRoleUser), "拒绝时零变更")
	})
}

// TestPermissionIDsOfUser 直授集读：只含直授表有效行（经角色路径获得的权限点
// 不在内）、按权限点 id 升序；无直授为空集非错误；非事务读与落库一致。
func TestPermissionIDsOfUser(t *testing.T) {
	s := seedDirectGrant(t)
	ctx := context.Background()
	grant := NewRbacUserPermission()

	ids, err := grant.PermissionIDsOfUser(ctx, noRoleUser)
	require.NoError(t, err)
	assert.Empty(t, ids, "无直授为空集")

	// 用户 3 绑 low（经角色路径持有 held）+ 直授 free：直授集只有 free
	require.NoError(t, NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{{UserID: noRoleUser, RoleID: s.low}}))
	require.NoError(t, NewRbacUserPermission().Creates(ctx, []*model.RbacUserPermission{
		{UserID: noRoleUser, PermissionID: s.free},
	}))

	ids, err = grant.PermissionIDsOfUser(ctx, noRoleUser)
	require.NoError(t, err)
	assert.Equal(t, []uint{s.free}, ids, "只含直授，不含经角色路径持有的权限点")

	// 全量替换保留交集 free、新增 held 后回读升序
	require.NoError(t, grant.ReplaceUserPermissionsGuarded(ctx, superHolderUser, noRoleUser, []uint{s.held, s.free}, superTitle))
	ids, err = grant.PermissionIDsOfUser(ctx, noRoleUser)
	require.NoError(t, err)
	assert.Equal(t, []uint{s.held, s.free}, ids, "升序")
}

// TestTxPermissionIDsOfUserHeldIncludesDirectGrants 持有集 = 角色路径 ∪ 直授，
// 两口径分立：不看权限点启停（边界裁决用持有口径）；软删直授不计入。
func TestTxPermissionIDsOfUserHeldIncludesDirectGrants(t *testing.T) {
	s := seedDirectGrant(t)
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())
	off := &model.Permission{Type: attr.PermissionTypeAPI, Title: directTitlePre + "off-held", Method: "GET", Path: "/admin/rbac/direct/off-held", State: 0}
	other := &model.Permission{Type: attr.PermissionTypeAPI, Title: directTitlePre + "other", Method: "GET", Path: "/admin/rbac/direct/other", State: 1}
	require.NoError(t, NewPermission().Create(ctx, off))
	require.NoError(t, NewPermission().Create(ctx, other))

	// 用户 3 无角色：直授 off（停用）、other；对 held 的直授软删
	require.NoError(t, NewRbacUserPermission().Creates(ctx, []*model.RbacUserPermission{
		{UserID: noRoleUser, PermissionID: off.ID},
		{UserID: noRoleUser, PermissionID: other.ID},
		{UserID: noRoleUser, PermissionID: s.held},
	}))
	require.NoError(t, db.Where("user_id = ? AND permission_id = ?", noRoleUser, s.held).
		Delete(&model.RbacUserPermission{}).Error)

	ids, err := txPermissionIDsOfUserHeld(db.WithContext(ctx), noRoleUser)
	require.NoError(t, err)
	assert.ElementsMatch(t, []uint{off.ID, other.ID}, ids, "直授计入持有集（不看启停）；软删直授不计入")

	ids, err = NewRbacUserRole().PermissionIDsOfUserHeld(ctx, noRoleUser)
	require.NoError(t, err)
	assert.ElementsMatch(t, []uint{off.ID, other.ID}, ids, "非事务读同口径")

	// 用户 2：经角色路径持 held + 直授 other → 并集去重
	require.NoError(t, NewRbacUserPermission().Creates(ctx, []*model.RbacUserPermission{
		{UserID: lowOnlyUser, PermissionID: other.ID},
		{UserID: lowOnlyUser, PermissionID: s.held},
	}))
	ids, err = txPermissionIDsOfUserHeld(db.WithContext(ctx), lowOnlyUser)
	require.NoError(t, err)
	assert.ElementsMatch(t, []uint{s.held, other.ID}, ids, "角色路径 ∪ 直授，重叠去重")
}

// TestConvergeMigratesDirectGrants 收敛重复权限点时直授随之迁移：指向被收敛
// 行的直授改指保留行；保留行上该用户已有活直授则去重软删；保留行上只有该用户
// 已软删直授时先复活再迁（唯一键不区分软删）。迁移先于软删——用户不因收敛
// 静默失去权限点。
func TestConvergeMigratesDirectGrants(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserPermission{}))

	cleanup := func() {
		db.Exec("DELETE FROM rbac_user_permissions WHERE user_id IN (131, 132, 133)")
		db.Exec("DELETE FROM role_permissions WHERE permission_id IN (SELECT id FROM permissions WHERE path LIKE '/conv-direct/%')")
		db.Exec("DELETE FROM permissions WHERE path LIKE '/conv-direct/%'")
	}
	cleanup()
	t.Cleanup(cleanup)

	const method = "GET"
	const path = "/conv-direct/dup"

	// 种子：同点两行（id 小者为保留行）
	ids := make([]uint, 0, 2)
	for i := 0; i < 2; i++ {
		p := &model.Permission{Type: attr.PermissionTypeAPI, Title: "dup", Method: method, Path: path, State: 1}
		require.NoError(t, NewPermission().Create(ctx, p))
		ids = append(ids, p.ID)
	}
	keep, extra := ids[0], ids[1]

	// 用户 131：只在多余行上直授（改指）；用户 132：两行都直授（去重软删）；
	// 用户 133：保留行上直授已软删、多余行上活直授（复活迁移）
	require.NoError(t, NewRbacUserPermission().Creates(ctx, []*model.RbacUserPermission{
		{UserID: 131, PermissionID: extra},
		{UserID: 132, PermissionID: keep},
		{UserID: 132, PermissionID: extra},
		{UserID: 133, PermissionID: keep},
		{UserID: 133, PermissionID: extra},
	}))
	require.NoError(t, db.Model(&model.RbacUserPermission{}).
		Where("user_id = ? AND permission_id = ?", 133, keep).
		Update("deleted_at", time.Now()).Error)

	merged, moved, err := NewPermission().ConvergeDuplicateAPIPoints(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(1), merged, "多余行收敛 1 行")
	assert.Equal(t, int64(2), moved, "迁移直授 2 条（131 改指、133 复活）")

	// 直授终态：三人都只在保留行上恰有一条活直授
	for _, uid := range []uint{131, 132, 133} {
		var live []uint
		require.NoError(t, db.Model(&model.RbacUserPermission{}).Where("user_id = ? AND deleted_at IS NULL", uid).
			Pluck("permission_id", &live).Error, "用户 %d", uid)
		assert.Equal(t, []uint{keep}, live, "用户 %d 的活直授应只在保留行上", uid)
	}
	// 132 在多余行上的直授被去重软删（行仍在，不越权改指）
	var dedup int64
	require.NoError(t, db.Unscoped().Model(&model.RbacUserPermission{}).
		Where("user_id = ? AND permission_id = ? AND deleted_at IS NOT NULL", 132, extra).
		Count(&dedup).Error)
	assert.Equal(t, int64(1), dedup, "与保留行重复的直授去重软删")
	// 133 在多余行上的直授同样落为软删（活直授已在保留行上复活）
	var revivedDup int64
	require.NoError(t, db.Unscoped().Model(&model.RbacUserPermission{}).
		Where("user_id = ? AND permission_id = ? AND deleted_at IS NOT NULL", 133, extra).
		Count(&revivedDup).Error)
	assert.Equal(t, int64(1), revivedDup)
}

// TestConvergeMigratesMenuEntry 收敛重复权限点时页面入口引用随之迁移：入口
// 指向被收敛行的未删页面改指保留行（已软删页面不动——软删视同不存在，不值得
// 改写）。否则页面入口落在软删权限点上：合并授权因入口不变量拒绝，页面在手工
// 改入口前不可授权。页面入口改指不计入绑定迁移数。
func TestConvergeMigratesMenuEntry(t *testing.T) {
	seedBoundary(t) // super 持有人（合并授权的操作者）
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())
	require.NoError(t, db.AutoMigrate(&model.Menu{}, &model.RoleMenu{}))

	cleanup := func() {
		db.Exec("DELETE FROM role_menus WHERE role_id IN (SELECT id FROM roles WHERE title = 'conv-menu-r')")
		db.Exec("DELETE FROM menus WHERE path LIKE '/conv-menu%'")
		db.Exec("DELETE FROM role_permissions WHERE permission_id IN (SELECT id FROM permissions WHERE path LIKE '/conv-menu/%')")
		db.Exec("DELETE FROM permissions WHERE path LIKE '/conv-menu/%'")
		db.Exec("DELETE FROM roles WHERE title = 'conv-menu-r'")
	}
	cleanup()
	t.Cleanup(cleanup)

	const method = "GET"
	const path = "/conv-menu/dup"
	ids := make([]uint, 0, 2)
	for i := 0; i < 2; i++ {
		p := &model.Permission{Type: attr.PermissionTypeAPI, Title: "dup", Method: method, Path: path, State: 1}
		require.NoError(t, NewPermission().Create(ctx, p))
		ids = append(ids, p.ID)
	}
	keep, extra := ids[0], ids[1]

	// 页面入口指向多余行；另有一枚同样指向多余行、随后软删的页面
	page := &model.Menu{Title: "conv-menu-page", Type: attr.MenuTypePage, Path: "/conv-menu/page", PermissionID: extra, State: 1}
	removed := &model.Menu{Title: "conv-menu-removed", Type: attr.MenuTypePage, Path: "/conv-menu/removed", PermissionID: extra, State: 1}
	require.NoError(t, NewMenu().Create(ctx, page))
	require.NoError(t, NewMenu().Create(ctx, removed))
	_, err := NewMenu().Delete(ctx, removed.ID)
	require.NoError(t, err)

	role := &model.Role{Title: "conv-menu-r", State: 1}
	require.NoError(t, NewRole().Create(ctx, role))

	merged, moved, err := NewPermission().ConvergeDuplicateAPIPoints(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(1), merged, "多余行收敛 1 行")
	assert.Equal(t, int64(0), moved, "页面入口改指不计入绑定迁移数")

	// 未删页面的入口改指保留行
	var got model.Menu
	require.NoError(t, db.Where("id = ?", page.ID).First(&got).Error)
	assert.Equal(t, keep, got.PermissionID, "页面入口应改指保留行")

	// 已软删页面不动（含软删读）
	var gone model.Menu
	require.NoError(t, db.Unscoped().Where("id = ?", removed.ID).First(&gone).Error)
	assert.Equal(t, extra, gone.PermissionID, "已软删页面的入口引用不改写")

	// 合并授权：授出该页面须连同改指后的入口权限点一并成功（收敛前入口指向
	// 软删行时该请求被入口不变量拒绝）
	require.NoError(t, NewRoleAuthorization().ReplaceAuthorizationGuarded(ctx, superHolderUser, role.ID, []uint{page.ID}, []uint{keep}, superTitle),
		"入口改指保留行后，授出页面连同入口权限点应成功")
	assert.Equal(t, []uint{page.ID}, menuIDsOfRole(t, role.ID))
	assert.Equal(t, []uint{keep}, permissionIDsOfRole(t, role.ID))
}
