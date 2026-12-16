package dao

import (
	"context"
	"errors"
	"testing"

	"github.com/gomooth/xerror"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
)

// 角色授权用例的菜单/权限点/角色名前缀（用例前后按前缀清理）。
const authzTitlePre = "authz-"

// authzSeed 角色授权用例种子：角色 R；菜单 目录 D、页面 P（入口权限点 E）、
// 页面 P2（无入口）；权限点 E、X、Y。
type authzSeed struct {
	super, role              uint
	dir, page, entrylessPage uint
	entry, permX, permY      uint
}

// seedAuthorization 复用授权边界种子（保留角色 super；用户 1、4=super 持有人、
// 用户 2=仅持 low、用户 3=无绑定），另建角色 R 与菜单/权限点；非 super 操作者
// （用户 2，经角色 low）只持有权限点 X。
func seedAuthorization(t *testing.T) authzSeed {
	t.Helper()
	r := seedBoundary(t)
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())
	require.NoError(t, db.AutoMigrate(&model.Menu{}, &model.RoleMenu{}))

	cleanup := func() {
		db.Exec("DELETE FROM role_menus WHERE role_id IN (SELECT id FROM roles WHERE title LIKE ?)", authzTitlePre+"%")
		db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title LIKE ?)", authzTitlePre+"%")
		db.Exec("DELETE FROM role_permissions WHERE permission_id IN (SELECT id FROM permissions WHERE title LIKE ?)", authzTitlePre+"%")
		db.Exec("DELETE FROM menus WHERE title LIKE ?", authzTitlePre+"%")
		db.Exec("DELETE FROM permissions WHERE title LIKE ?", authzTitlePre+"%")
		db.Exec("DELETE FROM roles WHERE title LIKE ?", authzTitlePre+"%")
	}
	cleanup()
	t.Cleanup(cleanup)

	role := &model.Role{Title: authzTitlePre + "r", State: 1}
	require.NoError(t, NewRole().Create(ctx, role))
	dir := &model.Menu{Title: authzTitlePre + "dir", Type: attr.MenuTypeDirectory, State: 1}
	page := &model.Menu{Title: authzTitlePre + "page", Type: attr.MenuTypePage, Path: "/authz/page", State: 1}
	entryless := &model.Menu{Title: authzTitlePre + "entryless", Type: attr.MenuTypePage, Path: "/authz/entryless", State: 1}
	require.NoError(t, NewMenu().Create(ctx, dir))
	require.NoError(t, NewMenu().Create(ctx, page))
	require.NoError(t, NewMenu().Create(ctx, entryless))
	entry := &model.Permission{Type: attr.PermissionTypeAPI, Title: authzTitlePre + "entry", Method: "GET", Path: "/admin/rbac/authz/entry", State: 1}
	permX := &model.Permission{Type: attr.PermissionTypeAPI, Title: authzTitlePre + "x", Method: "GET", Path: "/admin/rbac/authz/x", State: 1}
	permY := &model.Permission{Type: attr.PermissionTypeAPI, Title: authzTitlePre + "y", Method: "POST", Path: "/admin/rbac/authz/y", State: 1}
	require.NoError(t, NewPermission().Create(ctx, entry))
	require.NoError(t, NewPermission().Create(ctx, permX))
	require.NoError(t, NewPermission().Create(ctx, permY))
	page.PermissionID = entry.ID
	require.NoError(t, NewMenu().Save(ctx, page))

	// 非 super 操作者（用户 2）经角色 low 只持有 X
	require.NoError(t, NewRolePermission().Creates(ctx, []*model.RolePermission{
		{RoleID: r.low, PermissionID: permX.ID},
	}))
	return authzSeed{
		super: r.super, role: role.ID,
		dir: dir.ID, page: page.ID, entrylessPage: entryless.ID,
		entry: entry.ID, permX: permX.ID, permY: permY.ID,
	}
}

// menuIDsOfRole 角色当前有效菜单绑定（升序；落库结果的独立口径，不经被测读路径）。
func menuIDsOfRole(t *testing.T, roleID uint) []uint {
	t.Helper()
	db, _ := global.Database().Get(DBName())
	var ids []uint
	require.NoError(t, db.Model(&model.RoleMenu{}).Where("role_id = ?", roleID).
		Order("menu_id ASC").Pluck("menu_id", &ids).Error)
	return ids
}

// permissionIDsOfRole 角色当前有效权限点绑定（升序；独立口径）。
func permissionIDsOfRole(t *testing.T, roleID uint) []uint {
	t.Helper()
	db, _ := global.Database().Get(DBName())
	var ids []uint
	require.NoError(t, db.Model(&model.RolePermission{}).Where("role_id = ?", roleID).
		Order("permission_id ASC").Pluck("permission_id", &ids).Error)
	return ids
}

// TestReplaceAuthorizationGuarded 角色授权全量替换（菜单绑定与权限点绑定单事务
// 双写）的守卫边界与入口点不变量。种子：super 角色 S、角色 R；菜单 目录D、
// 页面P(入口=E)、页面P2(无入口)；权限点 E、X、Y。
func TestReplaceAuthorizationGuarded(t *testing.T) {
	ctx := context.Background()
	authz := NewRoleAuthorization()

	t.Run("A_super操作者双写成功并升序回读", func(t *testing.T) {
		s := seedAuthorization(t)
		// 乱序提交：回读须升序
		require.NoError(t, authz.ReplaceAuthorizationGuarded(ctx, superHolderUser, s.role,
			[]uint{s.page, s.dir}, []uint{s.permX, s.entry}, superTitle))
		got, err := authz.AuthorizationOfRole(ctx, s.role)
		require.NoError(t, err)
		assert.Equal(t, []uint{s.dir, s.page}, got.MenuIDs, "菜单 id 集升序")
		assert.Equal(t, []uint{s.entry, s.permX}, got.PermissionIDs, "权限点 id 集升序")

		// 差集替换：收回页面再授回——软删行复活而非新建（唯一索引下重建必撞）
		require.NoError(t, authz.ReplaceAuthorizationGuarded(ctx, superHolderUser, s.role,
			[]uint{s.dir}, []uint{s.entry, s.permX}, superTitle))
		assert.Equal(t, []uint{s.dir}, menuIDsOfRole(t, s.role), "差集：页面 P 收回")
		assert.Equal(t, []uint{s.entry, s.permX}, permissionIDsOfRole(t, s.role), "交集保留")
		require.NoError(t, authz.ReplaceAuthorizationGuarded(ctx, superHolderUser, s.role,
			[]uint{s.page, s.dir}, []uint{s.entry, s.permX}, superTitle))
		assert.Equal(t, []uint{s.dir, s.page}, menuIDsOfRole(t, s.role), "软删行复活")
		db, _ := global.Database().Get(DBName())
		var rows int64
		require.NoError(t, db.Unscoped().Model(&model.RoleMenu{}).Where("role_id = ?", s.role).Count(&rows).Error)
		assert.Equal(t, int64(2), rows, "复活而非新建（含软删的行数不变）")
	})

	t.Run("B_非super新增未持有权限点拒绝", func(t *testing.T) {
		s := seedAuthorization(t)
		require.NoError(t, authz.ReplaceAuthorizationGuarded(ctx, superHolderUser, s.role,
			[]uint{s.dir}, []uint{s.permX}, superTitle))
		assertBizCode(t, authz.ReplaceAuthorizationGuarded(ctx, lowOnlyUser, s.role,
			[]uint{s.dir}, []uint{s.permX, s.permY}, superTitle),
			ecode.AuthorizationExceedsActor.Code())
		assert.Equal(t, []uint{s.dir}, menuIDsOfRole(t, s.role), "拒绝时菜单绑定零变更")
		assert.Equal(t, []uint{s.permX}, permissionIDsOfRole(t, s.role), "拒绝时权限绑定零变更")
	})

	t.Run("C_非super收回未持有权限点放行", func(t *testing.T) {
		s := seedAuthorization(t)
		require.NoError(t, authz.ReplaceAuthorizationGuarded(ctx, superHolderUser, s.role,
			[]uint{s.dir}, []uint{s.permX, s.permY}, superTitle))
		// 操作者仅持 X：提交 [X]（收回未持有的 Y）放行
		require.NoError(t, authz.ReplaceAuthorizationGuarded(ctx, lowOnlyUser, s.role,
			[]uint{s.dir}, []uint{s.permX}, superTitle))
		assert.Equal(t, []uint{s.permX}, permissionIDsOfRole(t, s.role), "收回不受持有集约束")

		// 收回与新增混合：新增部分仍拒（[X] → [Y]：Y 为新增且未持有）
		assertBizCode(t, authz.ReplaceAuthorizationGuarded(ctx, lowOnlyUser, s.role,
			[]uint{s.dir}, []uint{s.permY}, superTitle),
			ecode.AuthorizationExceedsActor.Code())
		assert.Equal(t, []uint{s.permX}, permissionIDsOfRole(t, s.role), "拒绝时零变更")
	})

	t.Run("D_目标角色为super拒绝", func(t *testing.T) {
		s := seedAuthorization(t)
		before, err := authz.AuthorizationOfRole(ctx, s.super)
		require.NoError(t, err)
		assertBizCode(t, authz.ReplaceAuthorizationGuarded(ctx, superHolderUser, s.super,
			[]uint{s.dir}, []uint{s.permX}, superTitle),
			ecode.RoleSuperProtected.Code())
		// 保留角色保护先于授予范围：非 super 操作者同一请求同码
		assertBizCode(t, authz.ReplaceAuthorizationGuarded(ctx, lowOnlyUser, s.super,
			[]uint{s.dir}, []uint{s.permY}, superTitle),
			ecode.RoleSuperProtected.Code())
		after, err := authz.AuthorizationOfRole(ctx, s.super)
		require.NoError(t, err)
		assert.Equal(t, before, after, "拒绝时零变更")
	})

	t.Run("E_菜单不存在拒绝", func(t *testing.T) {
		s := seedAuthorization(t)
		assertBizCode(t, authz.ReplaceAuthorizationGuarded(ctx, superHolderUser, s.role,
			[]uint{s.dir, 99999}, []uint{s.permX}, superTitle),
			ecode.MenusNotFound.Code())
		assert.Empty(t, menuIDsOfRole(t, s.role), "拒绝时零变更")
		assert.Empty(t, permissionIDsOfRole(t, s.role), "拒绝时零变更")

		// 软删菜单视同不存在
		deleted := &model.Menu{Title: authzTitlePre + "deleted", Type: attr.MenuTypeDirectory, State: 1}
		require.NoError(t, NewMenu().Create(ctx, deleted))
		_, err := NewMenu().Delete(ctx, deleted.ID)
		require.NoError(t, err)
		assertBizCode(t, authz.ReplaceAuthorizationGuarded(ctx, superHolderUser, s.role,
			[]uint{deleted.ID}, nil, superTitle),
			ecode.MenusNotFound.Code())
	})

	t.Run("F_页面缺入口权限点拒绝", func(t *testing.T) {
		s := seedAuthorization(t)
		assertBizCode(t, authz.ReplaceAuthorizationGuarded(ctx, superHolderUser, s.role,
			[]uint{s.page}, []uint{s.permX}, superTitle),
			ecode.MenuEntryPermissionRequired.Code())
		assert.Empty(t, menuIDsOfRole(t, s.role), "拒绝时菜单绑定零变更")
		assert.Empty(t, permissionIDsOfRole(t, s.role), "拒绝时权限绑定零变更")

		// 不变量不看菜单启停：停用页面同样受约束
		db, _ := global.Database().Get(DBName())
		require.NoError(t, db.Model(&model.Menu{}).Where("id = ?", s.page).Update("state", 0).Error)
		assertBizCode(t, authz.ReplaceAuthorizationGuarded(ctx, superHolderUser, s.role,
			[]uint{s.page}, []uint{s.permX}, superTitle),
			ecode.MenuEntryPermissionRequired.Code())

		// 非 super 操作者同受约束（边界放行后落入不变量）
		assertBizCode(t, authz.ReplaceAuthorizationGuarded(ctx, lowOnlyUser, s.role,
			[]uint{s.page}, []uint{s.permX}, superTitle),
			ecode.MenuEntryPermissionRequired.Code())
	})

	t.Run("G_目录与无入口页面不受不变量约束", func(t *testing.T) {
		s := seedAuthorization(t)
		require.NoError(t, authz.ReplaceAuthorizationGuarded(ctx, superHolderUser, s.role,
			[]uint{s.entrylessPage, s.dir}, nil, superTitle))
		got, err := authz.AuthorizationOfRole(ctx, s.role)
		require.NoError(t, err)
		assert.Equal(t, []uint{s.dir, s.entrylessPage}, got.MenuIDs)
		assert.Empty(t, got.PermissionIDs)

		// 清空：两表同时清空
		require.NoError(t, authz.ReplaceAuthorizationGuarded(ctx, superHolderUser, s.role, nil, nil, superTitle))
		got, err = authz.AuthorizationOfRole(ctx, s.role)
		require.NoError(t, err)
		assert.Empty(t, got.MenuIDs)
		assert.Empty(t, got.PermissionIDs)
	})

	t.Run("H_权限点不存在拒绝", func(t *testing.T) {
		s := seedAuthorization(t)
		assertBizCode(t, authz.ReplaceAuthorizationGuarded(ctx, superHolderUser, s.role,
			[]uint{s.dir}, []uint{s.permX, 99999}, superTitle),
			ecode.PermissionsNotFound.Code())
		assert.Empty(t, menuIDsOfRole(t, s.role), "拒绝时零变更")
		assert.Empty(t, permissionIDsOfRole(t, s.role), "拒绝时零变更")
	})

	t.Run("I_拒绝时两表零变更", func(t *testing.T) {
		s := seedAuthorization(t)
		require.NoError(t, authz.ReplaceAuthorizationGuarded(ctx, superHolderUser, s.role,
			[]uint{s.dir, s.page}, []uint{s.entry, s.permX}, superTitle))
		before, err := authz.AuthorizationOfRole(ctx, s.role)
		require.NoError(t, err)

		// 入口点不变量拒绝：请求同时改动菜单集（增 P2、删 D）——被拒则菜单集不得变
		assertBizCode(t, authz.ReplaceAuthorizationGuarded(ctx, superHolderUser, s.role,
			[]uint{s.entrylessPage, s.page}, []uint{s.permX}, superTitle),
			ecode.MenuEntryPermissionRequired.Code())
		// 授予范围拒绝
		assertBizCode(t, authz.ReplaceAuthorizationGuarded(ctx, lowOnlyUser, s.role,
			[]uint{s.entrylessPage}, []uint{s.permY}, superTitle),
			ecode.AuthorizationExceedsActor.Code())

		after, err := authz.AuthorizationOfRole(ctx, s.role)
		require.NoError(t, err)
		assert.Equal(t, before, after, "拒绝时两表均不变")
	})

	t.Run("规则序_靠前的先判", func(t *testing.T) {
		s := seedAuthorization(t)
		// 角色不存在 → 101002
		assertBizCode(t, authz.ReplaceAuthorizationGuarded(ctx, superHolderUser, 99999,
			[]uint{s.dir}, []uint{s.permX}, superTitle), ecode.RolesNotFound.Code())
		// 授予范围（101025）先于菜单存在性（101008）
		assertBizCode(t, authz.ReplaceAuthorizationGuarded(ctx, lowOnlyUser, s.role,
			[]uint{99999}, []uint{s.permY}, superTitle), ecode.AuthorizationExceedsActor.Code())
		// 菜单存在性（101008）先于入口点不变量（101029）
		assertBizCode(t, authz.ReplaceAuthorizationGuarded(ctx, superHolderUser, s.role,
			[]uint{s.page, 99999}, []uint{s.permX}, superTitle), ecode.MenusNotFound.Code())
		// 入口点不变量（101029）先于权限点存在性（101003）
		assertBizCode(t, authz.ReplaceAuthorizationGuarded(ctx, superHolderUser, s.role,
			[]uint{s.page}, []uint{s.permX, 99999}, superTitle), ecode.MenuEntryPermissionRequired.Code())
		assert.Empty(t, menuIDsOfRole(t, s.role), "拒绝时零变更")
		assert.Empty(t, permissionIDsOfRole(t, s.role), "拒绝时零变更")
	})
}

// TestReplaceAuthorizationFailDirections 边界读失败的落向是安全语义——只收紧
// 不放开：操作者 super 判定出错按「非 super」论、持有集读错按空集论（均落入
// 授予范围守卫）；保留角色定位出错中止事务。故障经包级注入缝模拟（仅测试设置）。
func TestReplaceAuthorizationFailDirections(t *testing.T) {
	s := seedAuthorization(t)
	ctx := context.Background()
	authz := NewRoleAuthorization()

	// 无故障基线：super 持有人可授任意权限点；清空放行
	require.NoError(t, authz.ReplaceAuthorizationGuarded(ctx, superHolderUser, s.role,
		[]uint{s.dir}, []uint{s.permY}, superTitle))
	require.NoError(t, authz.ReplaceAuthorizationGuarded(ctx, superHolderUser, s.role, nil, nil, superTitle))

	t.Run("操作者判定出错按非super论", func(t *testing.T) {
		txFaultHook = func(_ *gorm.DB, read string, userID uint) error {
			if read == readIsSuper && userID == superHolderUser {
				return errors.New("injected: actor is_super read failed")
			}
			return nil
		}
		t.Cleanup(func() { txFaultHook = nil })

		assertBizCode(t, authz.ReplaceAuthorizationGuarded(ctx, superHolderUser, s.role,
			[]uint{s.dir}, []uint{s.permY}, superTitle), ecode.AuthorizationExceedsActor.Code())
		assert.Empty(t, menuIDsOfRole(t, s.role), "拒绝时零变更")
		assert.Empty(t, permissionIDsOfRole(t, s.role), "拒绝时零变更")
	})

	t.Run("持有集读错按空集论", func(t *testing.T) {
		// 角色现绑 [Y]：操作者（用户 2）实际持有 X，请求新增 X
		require.NoError(t, authz.ReplaceAuthorizationGuarded(ctx, superHolderUser, s.role,
			[]uint{s.dir}, []uint{s.permY}, superTitle))
		txFaultHook = func(_ *gorm.DB, read string, userID uint) error {
			if read == readPermissionIDs && userID == lowOnlyUser {
				return errors.New("injected: permission_ids read failed")
			}
			return nil
		}
		t.Cleanup(func() { txFaultHook = nil })

		// 读错按空集论：实际持有的 X 也按未持有拒绝
		assertBizCode(t, authz.ReplaceAuthorizationGuarded(ctx, lowOnlyUser, s.role,
			[]uint{s.dir}, []uint{s.permX, s.permY}, superTitle), ecode.AuthorizationExceedsActor.Code())
		assert.Equal(t, []uint{s.permY}, permissionIDsOfRole(t, s.role), "拒绝时零变更")
		// 纯收回不受持有集影响：提交 []（收回未持有的 Y、不新增）放行
		require.NoError(t, authz.ReplaceAuthorizationGuarded(ctx, lowOnlyUser, s.role, []uint{s.dir}, nil, superTitle))
		assert.Equal(t, []uint{s.dir}, menuIDsOfRole(t, s.role))
		assert.Empty(t, permissionIDsOfRole(t, s.role))
	})

	t.Run("保留角色定位出错中止事务", func(t *testing.T) {
		txFaultHook = func(_ *gorm.DB, read string, _ uint) error {
			if read == readSuperRole {
				return errors.New("injected: super_role read failed")
			}
			return nil
		}
		t.Cleanup(func() { txFaultHook = nil })

		err := authz.ReplaceAuthorizationGuarded(ctx, superHolderUser, s.role,
			[]uint{s.dir}, []uint{s.permY}, superTitle)
		require.Error(t, err, "读错误上抛而非放行")
		assert.False(t, xerror.IsErrorCode(err, ecode.AuthorizationExceedsActor.Code()))
		assert.Equal(t, []uint{s.dir}, menuIDsOfRole(t, s.role), "拒绝时零变更")
		assert.Empty(t, permissionIDsOfRole(t, s.role), "拒绝时零变更")
	})
}
