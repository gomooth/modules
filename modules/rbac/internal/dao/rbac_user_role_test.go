package dao

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/gomooth/xerror"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
)

// roleIDsOfUser 直接查有效绑定（落库结果的独立口径，不经被测读路径）。
func roleIDsOfUser(t *testing.T, userID uint) []uint {
	t.Helper()
	db, _ := global.Database().Get(DBName())
	var ids []uint
	require.NoError(t, db.Model(&model.RbacUserRole{}).Where("user_id = ?", userID).
		Order("role_id ASC").Pluck("role_id", &ids).Error)
	return ids
}

// assertBizCode 断言错误携带指定业务码。
func assertBizCode(t *testing.T, err error, code int) {
	t.Helper()
	require.Error(t, err)
	assert.True(t, xerror.IsErrorCode(err, code), "应返回业务码 %d，got %v", code, err)
}

// TestReplaceUserRolesGuardBoundary 用户-角色替换的授权边界（谁能分配角色）。
// 种子：用户 1=super 持有人、用户 2=仅 low、用户 3=无绑定；每个子用例自持种子。
func TestReplaceUserRolesGuardBoundary(t *testing.T) {
	ctx := context.Background()
	bind := NewRbacUserRole()

	t.Run("A_非super授super拒绝", func(t *testing.T) {
		r := seedBoundary(t)
		assertBizCode(t, bind.ReplaceUserRoles(ctx, lowOnlyUser, noRoleUser, []uint{r.super}, superTitle),
			ecode.RoleSuperPrivilegeRequired.Code())
		assert.Empty(t, roleIDsOfUser(t, noRoleUser), "拒绝时零变更")
	})

	t.Run("B_非super改super持有人角色集拒绝", func(t *testing.T) {
		r := seedBoundary(t)
		assertBizCode(t, bind.ReplaceUserRoles(ctx, lowOnlyUser, superHolderUser, []uint{r.high}, superTitle),
			ecode.RoleSuperPrivilegeRequired.Code())
		assert.Equal(t, []uint{r.super}, roleIDsOfUser(t, superHolderUser), "拒绝时零变更")
	})

	t.Run("C_持有人自摘super拒绝", func(t *testing.T) {
		r := seedBoundary(t)
		assertBizCode(t, bind.ReplaceUserRoles(ctx, superHolderUser, superHolderUser, []uint{r.high}, superTitle),
			ecode.RoleSelfSuperRevokeDenied.Code())
		assert.Equal(t, []uint{r.super}, roleIDsOfUser(t, superHolderUser), "拒绝时零变更")
	})

	t.Run("D_非super分配未持有角色拒绝", func(t *testing.T) {
		r := seedBoundary(t)
		assertBizCode(t, bind.ReplaceUserRoles(ctx, lowOnlyUser, noRoleUser, []uint{r.high}, superTitle),
			ecode.RoleGrantExceedsActor.Code())
		assert.Empty(t, roleIDsOfUser(t, noRoleUser), "拒绝时零变更")
	})

	t.Run("E_非super给自己绑定未持有角色拒绝", func(t *testing.T) {
		r := seedBoundary(t)
		assertBizCode(t, bind.ReplaceUserRoles(ctx, lowOnlyUser, lowOnlyUser, []uint{r.high}, superTitle),
			ecode.RoleGrantExceedsActor.Code())
		assert.Equal(t, []uint{r.low}, roleIDsOfUser(t, lowOnlyUser), "拒绝时零变更")
	})

	t.Run("F_非super收回放行", func(t *testing.T) {
		seedBoundary(t)
		// 用户 2 给自己绑 []：移除 low、不新增
		require.NoError(t, bind.ReplaceUserRoles(ctx, lowOnlyUser, lowOnlyUser, nil, superTitle))
		assert.Empty(t, roleIDsOfUser(t, lowOnlyUser))
	})

	t.Run("G_super放行", func(t *testing.T) {
		r := seedBoundary(t)
		require.NoError(t, bind.ReplaceUserRoles(ctx, superHolderUser, noRoleUser, []uint{r.high, r.super}, superTitle))
		assert.ElementsMatch(t, []uint{r.high, r.super}, roleIDsOfUser(t, noRoleUser))
	})

	t.Run("H_拒绝时零变更", func(t *testing.T) {
		r := seedBoundary(t)
		// 复跑 E 的请求：被拒后目标用户 3 的绑定不变、操作者自身也不变
		assertBizCode(t, bind.ReplaceUserRoles(ctx, lowOnlyUser, lowOnlyUser, []uint{r.high}, superTitle),
			ecode.RoleGrantExceedsActor.Code())
		assert.Empty(t, roleIDsOfUser(t, noRoleUser), "他人绑定不受影响")
		assert.Equal(t, []uint{r.low}, roleIDsOfUser(t, lowOnlyUser))
	})

	t.Run("非super可授自己持有的角色", func(t *testing.T) {
		r := seedBoundary(t)
		require.NoError(t, bind.ReplaceUserRoles(ctx, lowOnlyUser, noRoleUser, []uint{r.low}, superTitle))
		assert.Equal(t, []uint{r.low}, roleIDsOfUser(t, noRoleUser))
	})

	t.Run("非super给super持有人补绑自己持有的角色拒绝", func(t *testing.T) {
		r := seedBoundary(t)
		// 目标是 super 持有人：即使不新增超管、只追加自己持有的角色也拒绝
		assertBizCode(t, bind.ReplaceUserRoles(ctx, lowOnlyUser, superHolderUser, []uint{r.super, r.low}, superTitle),
			ecode.RoleSuperPrivilegeRequired.Code())
		assert.Equal(t, []uint{r.super}, roleIDsOfUser(t, superHolderUser))
	})

	t.Run("最后持有人守卫先于其余规则", func(t *testing.T) {
		r := seedBoundary(t)
		// 收回第二位持有人后 1 成唯一持有人：B/C 的同一请求改判 101022
		// （移除 super 且系统将无持有人——不被授 super 资格/自摘拒绝抢占）
		db, _ := global.Database().Get(DBName())
		require.NoError(t, db.Where("user_id = ?", secondSuperHolderUser).Delete(&model.RbacUserRole{}).Error)

		assertBizCode(t, bind.ReplaceUserRoles(ctx, lowOnlyUser, superHolderUser, []uint{r.high}, superTitle),
			ecode.SuperHolderProtected.Code())
		assertBizCode(t, bind.ReplaceUserRoles(ctx, superHolderUser, superHolderUser, []uint{r.high}, superTitle),
			ecode.SuperHolderProtected.Code())
		assert.Equal(t, []uint{r.super}, roleIDsOfUser(t, superHolderUser), "拒绝时零变更")
	})
}

// TestReplaceUserRolesConcurrentLastSuperHolder 并发换绑守卫：两位 super 持有人
// 互为操作者、各自把**对方**换绑为普通角色（新集合不含 super），两请求同时进入
// 事务——守卫必须在事务内重判：两者都基于「还有别人」的旧值放行会让系统失去
// 全部有效 super 持有人。
//
// 直接调 dao 的事务路径、不经 service 预检：被拒一方必须出自事务内的最后持有
// 人守卫（101022）。预检与事务内判定虽是同一判定函数，经 service 调用时却无
// 从区分被拒发生在预检还是事务内——直调 dao 才使这条断言不可被预检绕过。
//
// 行锁让两事务在保留角色行上串行化（MySQL/PostgreSQL FOR UPDATE）：后到者读到
// 先到者已提交的持有集、仅剩目标一人而拒绝——恰好一个放行、一个被拒，落库后
// 仍有有效持有人。sqlite 无行锁，由单写者规则兜底：后到者可能以驱动的写锁错误
// （database is locked）退出而非业务码，系统同样不会失去全部持有人。
func TestReplaceUserRolesConcurrentLastSuperHolder(t *testing.T) {
	r := seedBoundary(t)
	ctx := context.Background()
	db, _ := global.Database().Get(DBName())
	bind := NewRbacUserRole()

	rowLockDialect := false
	switch db.Dialector.Name() {
	case "mysql", "postgres":
		rowLockDialect = true
	}

	type outcome struct {
		actor, target uint
		err           error
	}
	results := []outcome{
		{actor: secondSuperHolderUser, target: superHolderUser},
		{actor: superHolderUser, target: secondSuperHolderUser},
	}
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	for i := range results {
		ready.Add(1)
		done.Add(1)
		go func(o *outcome) {
			defer done.Done()
			ready.Done()
			<-start
			o.err = bind.ReplaceUserRoles(context.Background(), o.actor, o.target, []uint{r.high}, superTitle)
		}(&results[i])
	}
	ready.Wait()
	close(start) // 两请求同时进入守卫/写入段
	done.Wait()

	successes := 0
	for _, o := range results {
		if o.err == nil {
			successes++
			assert.Equal(t, []uint{r.high}, roleIDsOfUser(t, o.target), "放行一方：目标换绑为普通角色")
			continue
		}
		assert.Equal(t, []uint{r.super}, roleIDsOfUser(t, o.target), "被拒一方零变更：目标仍持 super")
		if rowLockDialect {
			assertBizCode(t, o.err, ecode.SuperHolderProtected.Code())
			continue
		}
		assert.True(t, xerror.IsErrorCode(o.err, ecode.SuperHolderProtected.Code()) ||
			strings.Contains(strings.ToLower(o.err.Error()), "database is locked"),
			"被拒一方应出自最后持有人守卫（101022），或为 sqlite 单写者的写锁错误，got %v", o.err)
	}
	if rowLockDialect {
		assert.Equal(t, 1, successes, "行锁串行化下先到者必放行：恰好一个成功、一个被事务内守卫拒绝")
	} else {
		assert.LessOrEqual(t, successes, 1, "并发换掉两个不同的 super 持有人，至多一个放行")
	}
	assert.GreaterOrEqual(t, len(results)-successes, 1, "至少一个被拒（两者都放行即失去全部有效持有人）")

	holders, err := bind.UserIDsOfRole(ctx, r.super)
	require.NoError(t, err)
	assert.Len(t, holders, 1, "并发换绑落库后系统仍有有效 super 持有人（恰一位）")
}

// TestReplaceUserRolesFailDirections 边界读失败的落向是安全语义——任何读失败
// 都只收紧不放开：目标侧 super 判定出错按「持 super」论；操作者 super 判定
// 出错按「非 super」论；持有集读错按空集论；保留角色定位出错中止事务。
// 故障经包级注入缝模拟（仅测试设置）。
func TestReplaceUserRolesFailDirections(t *testing.T) {
	r := seedBoundary(t)
	ctx := context.Background()
	bind := NewRbacUserRole()

	// 无故障基线：用户 2 给 3 绑自己持有的 low 放行
	require.NoError(t, bind.ReplaceUserRoles(ctx, lowOnlyUser, noRoleUser, []uint{r.low}, superTitle))
	require.NoError(t, bind.ReplaceUserRoles(ctx, lowOnlyUser, noRoleUser, nil, superTitle))
	// 无故障基线：super 持有人给 3 绑任意角色放行
	require.NoError(t, bind.ReplaceUserRoles(ctx, superHolderUser, noRoleUser, []uint{r.high}, superTitle))
	require.NoError(t, bind.ReplaceUserRoles(ctx, superHolderUser, noRoleUser, nil, superTitle))

	t.Run("目标侧判定出错按持super论", func(t *testing.T) {
		txFaultHook = func(_ *gorm.DB, read string, userID uint) error {
			if read == readIsSuper && userID == noRoleUser {
				return errors.New("injected: target is_super read failed")
			}
			return nil
		}
		t.Cleanup(func() { txFaultHook = nil })

		assertBizCode(t, bind.ReplaceUserRoles(ctx, lowOnlyUser, noRoleUser, []uint{r.low}, superTitle),
			ecode.RoleSuperPrivilegeRequired.Code())
		assert.Empty(t, roleIDsOfUser(t, noRoleUser), "拒绝时零变更")
	})

	t.Run("操作者判定出错按非super论", func(t *testing.T) {
		txFaultHook = func(_ *gorm.DB, read string, userID uint) error {
			if read == readIsSuper && userID == superHolderUser {
				return errors.New("injected: actor is_super read failed")
			}
			return nil
		}
		t.Cleanup(func() { txFaultHook = nil })

		// 授未持有角色：按非 super 论 → 落入授予范围守卫
		assertBizCode(t, bind.ReplaceUserRoles(ctx, superHolderUser, noRoleUser, []uint{r.high}, superTitle),
			ecode.RoleGrantExceedsActor.Code())
		// 授 super：按非 super 论 → 拒
		assertBizCode(t, bind.ReplaceUserRoles(ctx, superHolderUser, noRoleUser, []uint{r.super}, superTitle),
			ecode.RoleSuperPrivilegeRequired.Code())
		assert.Empty(t, roleIDsOfUser(t, noRoleUser), "拒绝时零变更")
	})

	t.Run("持有集读错按空集论", func(t *testing.T) {
		txFaultHook = func(_ *gorm.DB, read string, userID uint) error {
			if read == readRolesHeld && userID == lowOnlyUser {
				return errors.New("injected: roles_held read failed")
			}
			return nil
		}
		t.Cleanup(func() { txFaultHook = nil })

		// 任何新增都越界
		assertBizCode(t, bind.ReplaceUserRoles(ctx, lowOnlyUser, noRoleUser, []uint{r.low}, superTitle),
			ecode.RoleGrantExceedsActor.Code())
		assert.Empty(t, roleIDsOfUser(t, noRoleUser), "拒绝时零变更")
		// 纯收回不受持有集影响：用户 2 给自己绑 []（移除 low、不新增）放行
		require.NoError(t, bind.ReplaceUserRoles(ctx, lowOnlyUser, lowOnlyUser, nil, superTitle))
		assert.Empty(t, roleIDsOfUser(t, lowOnlyUser))
	})

	t.Run("保留角色定位出错中止事务", func(t *testing.T) {
		injected := errors.New("injected: super_role read failed")
		txFaultHook = func(_ *gorm.DB, read string, _ uint) error {
			if read == readSuperRole {
				return injected
			}
			return nil
		}
		t.Cleanup(func() { txFaultHook = nil })

		err := bind.ReplaceUserRoles(ctx, superHolderUser, noRoleUser, []uint{r.high}, superTitle)
		require.ErrorIs(t, err, injected, "保留角色定位的读错误原样上抛（不吞掉、不换码）而非放行")
		assert.False(t, xerror.IsErrorCode(err, ecode.RoleGrantExceedsActor.Code()))
		assert.Empty(t, roleIDsOfUser(t, noRoleUser), "拒绝时零变更")
	})
}
