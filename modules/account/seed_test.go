package account

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/gomooth/framework/dbutil/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/account/internal/dao"
	"server-api/modules/account/internal/helper"
	"server-api/modules/account/internal/model"
	adminuser "server-api/modules/account/internal/service/admin/user"
	sharedaudit "server-api/shared/audit"
)

// superActorCtx 带超管操作者身份的 ctx（固定主键 1：恒超管）：改固定主键 1 的
// 种子账号（恒超管目标）须经超管操作者发起（管理端修改防线），种子用例以
// 种子账号自身作为操作者。
func superActorCtx() context.Context {
	return sharedaudit.WithActor(context.Background(), sharedaudit.Actor{UserID: 1, Account: "seed-admin"})
}

// deleteSeedRows 硬删 ID=1 的用户及其角色、统计行（三表 Unscoped），并撤销
// 其踢下线封禁标记：降权用例的修改触发会经全局会话客户端向共享 Redis 槽位
// 写短期标记（TTL 覆盖 access 残余窗口），行删除不覆盖它——种子账号固定主键
// 1，残留标记会让守卫链对 ID=1 的请求假 401。表尚未建（进程独占测试库为空
// 库，迁移在其后执行）时跳过建表相关删除。
func deleteSeedRows() error {
	db, err := global.Database().Get("platform")
	if err != nil {
		return err
	}
	migrator := db.Migrator()
	for _, step := range []struct {
		table any
		where string
	}{
		{&model.UserRole{}, "user_id = ?"},
		{&model.UserStat{}, "user_id = ?"},
		{&model.User{}, "id = ?"},
	} {
		if !migrator.HasTable(step.table) {
			continue
		}
		if err := db.Unscoped().Where(step.where, 1).Delete(step.table).Error; err != nil {
			return err
		}
	}
	helper.UnblockAdminUser(context.Background(), 1)
	return nil
}

// clearSeedRows 清掉 ID=1 的用户、角色、统计行（三表 Unscoped），用例结束后再清一次。
func clearSeedRows(t *testing.T) {
	t.Helper()
	require.NoError(t, deleteSeedRows())
	t.Cleanup(func() { assert.NoError(t, deleteSeedRows()) })
}

// superRoleRowID 取 ID=1 的超管角色行主键（查不到即 require 失败）。
func superRoleRowID(t *testing.T) uint {
	t.Helper()
	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	var row model.UserRole
	require.NoError(t, db.Where("user_id = ? AND genre = ?", 1, uint8(RoleSuper)).First(&row).Error,
		"ID=1 的用户应持有超管角色行")
	return row.ID
}

// replaceSuperRoleRowWithFixedID 把 ID=1 用户的超管角色行换成主键 4242 的等价行：
// 重插得到的主键必然不同，断言不依赖自增水位。
func replaceSuperRoleRowWithFixedID(t *testing.T) {
	t.Helper()
	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	require.NoError(t, db.Unscoped().Where("user_id = ?", 1).Delete(&model.UserRole{}).Error)
	require.NoError(t, db.Create(&model.UserRole{ID: 4242, UserID: 1, Genre: uint8(RoleSuper)}).Error)
}

// TestSeedAdminSurvivesModifyOfSeedAdmin 经 service 层修改种子账号后再次执行种子不报错，且角色行主键不变。
func TestSeedAdminSurvivesModifyOfSeedAdmin(t *testing.T) {
	clearSeedRows(t)
	require.NoError(t, migrate(context.Background()))
	require.NoError(t, SeedAdmin("seed-admin", "seed-pass-123"))
	replaceSuperRoleRowWithFixedID(t)
	before := superRoleRowID(t)

	_, err := new(adminuser.Service).Modify(superActorCtx(), 1, &adminuser.ModifyRequest{
		Account: "seed-admin", Nickname: "改名", Genres: []int8{int8(RoleSuper)}, State: 1,
	})
	require.NoError(t, err)
	assert.Equal(t, before, superRoleRowID(t), "修改后角色行主键应保持")

	require.NoError(t, SeedAdmin("seed-admin", "seed-pass-123"), "修改过种子账号后再次执行种子应成功")
}

// TestSeedAdminRestoresSuperRoleAfterModify 种子账号的角色集被改成普通用户
// 后再次执行种子：超管角色行补回，普通用户角色行恰 1 条。损伤经直改库
// 模拟——修改通道防线已拒绝保留账号去 super（admin user Modify 11017），
// service 层不再能产生该状态；种子自愈面向的是库外改动（存量库历史数据、
// 直改库）。
func TestSeedAdminRestoresSuperRoleAfterModify(t *testing.T) {
	clearSeedRows(t)
	require.NoError(t, migrate(context.Background()))
	require.NoError(t, SeedAdmin("seed-admin", "seed-pass-123"))

	// 修改通道拒绝保留账号去 super（防线钉在 admin user Modify 用例），
	// 故直改库模拟降权后的角色集
	_, err := new(adminuser.Service).Modify(superActorCtx(), 1, &adminuser.ModifyRequest{
		Account: "seed-admin", Nickname: "降权", Genres: []int8{int8(RoleUser)}, State: 1,
	})
	require.Error(t, err, "保留账号去 super 的修改应被拒绝")

	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	require.NoError(t, db.Unscoped().Where("user_id = ?", 1).Delete(&model.UserRole{}).Error,
		"直改库清空角色行应成功")
	require.NoError(t, db.Create(&model.UserRole{UserID: 1, Genre: uint8(RoleUser)}).Error,
		"直改库写入普通用户角色行应成功")

	require.NoError(t, SeedAdmin("seed-admin", "seed-pass-123"), "角色被改后再次执行种子应成功")
	superRoleRowID(t) // 超管角色行应已补回（查不到即失败）

	var n int64
	require.NoError(t, db.Model(&model.UserRole{}).Where("user_id = ? AND genre = ?", 1, uint8(RoleUser)).Count(&n).Error)
	assert.EqualValues(t, 1, n, "普通用户角色行应恰 1 条")
}

// TestSeedAdminIdempotentWhenRoleRowIDIsNotOne 超管角色行主键不是 1 时种子仍幂等：连续执行不报错，既有角色行原样保留。
func TestSeedAdminIdempotentWhenRoleRowIDIsNotOne(t *testing.T) {
	clearSeedRows(t)
	require.NoError(t, migrate(context.Background()))
	require.NoError(t, SeedAdmin("seed-admin", "seed-pass-123"))
	replaceSuperRoleRowWithFixedID(t)

	require.NoError(t, SeedAdmin("seed-admin", "seed-pass-123"))
	require.NoError(t, SeedAdmin("seed-admin", "seed-pass-123"))

	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	var rows []model.UserRole
	require.NoError(t, db.Where("user_id = ?", 1).Find(&rows).Error)
	require.Len(t, rows, 1, "ID=1 的用户应恰有 1 条角色行")
	assert.EqualValues(t, 4242, rows[0].ID, "既有角色行应原样保留")
}

// TestSeedAdminTableMissingPointsToMigration 表不存在时的错误信息指路手工建表（不动共享测试库的表：对临时空库调自举本体）。
func TestSeedAdminTableMissingPointsToMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "empty.db")), &gorm.Config{})
	require.NoError(t, err)

	err = seedAdmin(db, "seed-admin", "seed-pass-123")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "建表")
}

// TestSeedAdminKeepsAutoIncrementUsable 种子管理员以固定主键 1 落库后，后续
// 不带主键创建的用户不应撞主键（PostgreSQL 首次启动时迁移的序列对齐先于
// 种子执行，种子落库后必须推进序列）。
func TestSeedAdminKeepsAutoIncrementUsable(t *testing.T) {
	clearSeedRows(t)
	require.NoError(t, migrate(context.Background()))
	require.NoError(t, SeedAdmin("seed-admin", "seed-pass-123"))

	require.NoError(t, dao.RemoveUserByAccountForTest("after-seed"))
	t.Cleanup(func() { assert.NoError(t, dao.RemoveUserByAccountForTest("after-seed")) })

	entity, err := new(adminuser.Service).Create(context.Background(), &adminuser.CreateRequest{
		Account:  "after-seed",
		Nickname: "after",
		Password: "after-pass-123",
		Genres:   []int8{int8(RoleUser)},
	})
	require.NoError(t, err, "种子后建第一个不带主键的用户不应撞主键")
	assert.Greater(t, entity.ID, uint(1), "新建用户的主键不应与种子管理员的固定主键 1 相同")
}
