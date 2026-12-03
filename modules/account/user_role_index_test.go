package account

import (
	"context"
	"testing"

	"github.com/gomooth/utils/userutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/dao"
	"server-api/modules/account/internal/model"
)

// TestUserRoleCompositeUnique user_roles 唯一性按 (genre, user_id) 组合判定——
// 同一角色允许多用户持有（修复前红：单列 genre 唯一 + INSERT IGNORE 静默丢弃
// 第二行）。
func TestUserRoleCompositeUnique(t *testing.T) {
	ctx := context.Background()
	require.NoError(t, migrate(ctx)) // 应用组合索引与遗留单列索引清理

	db, _ := global.Database().Get("platform")
	accountA := "role-idx-test-a@t.com"
	accountB := "role-idx-test-b@t.com"
	cleanup := func() {
		for _, acc := range []string{accountA, accountB} {
			var ids []uint
			db.Unscoped().Model(&model.User{}).Where("account = ?", acc).Pluck("id", &ids)
			if len(ids) > 0 {
				db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserRole{})
				db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserStat{})
				db.Unscoped().Where("id IN ?", ids).Delete(&model.User{})
			}
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	pwdHash, err := userutil.Sum("role-idx-123")
	require.NoError(t, err)
	create := func(acc string) {
		require.NoError(t, dao.NewUser().Create(ctx,
			[]int8{int8(RoleSuper)},
			&model.User{Account: acc, Nickname: "索引测试", Password: pwdHash, State: 1, CheckedGenre: uint8(RoleSuper)},
			&model.UserStat{FromPlatformID: attr.UserFromPlatformAccount},
		))
	}
	create(accountA)
	create(accountB) // 修复前：genre=1 已被占用，角色行被 INSERT IGNORE 静默丢弃

	var cnt int64
	db.Model(&model.UserRole{}).
		Joins("JOIN users ON users.id = user_roles.user_id").
		Where("users.account IN ?", []string{accountA, accountB}).
		Where("user_roles.genre = ?", uint8(RoleSuper)).
		Count(&cnt)
	assert.Equal(t, int64(2), cnt, "两个 RoleSuper 用户应各有一条角色行（组合唯一语义）")
}

// legacyUserRole 仅声明遗留的单列唯一索引（旧模型在 genre 列写 uniqueIndex
// 时的 gorm 自动命名 idx_user_roles_genre），与现模型共享 user_roles 表：
// 以它建索引只会建出遗留索引，不会重复建 uk_genre_user。
type legacyUserRole struct {
	Genre uint8 `gorm:"not null;uniqueIndex"`
}

func (legacyUserRole) TableName() string { return "user_roles" }

// clearUserRoleRowsForLegacyIndex 清空 user_roles：同包先跑用例可能留下多行同
// genre 记录，遗留的单列唯一索引建在 genre 列上，库内有重复即建索引失败。
// 角色行均为测试夹具数据（账号由各用例自建自清），清空不影响其他用例——
// 需要角色行的用例在自身建用户时一并重建。
func clearUserRoleRowsForLegacyIndex(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.NoError(t, db.Unscoped().Where("1 = 1").Delete(&model.UserRole{}).Error, "清空角色行以建遗留唯一索引")

	var dup int64
	require.NoError(t, db.Raw(
		"SELECT COUNT(*) FROM (SELECT genre FROM user_roles GROUP BY genre HAVING COUNT(*) > 1) AS d",
	).Scan(&dup).Error)
	require.Zero(t, dup, "构造自证：库内无重复 genre 行，遗留唯一索引可建立")
}

// createLegacyGenreUniqueIndex 手工建出遗留的单列唯一索引（gorm 自动命名
// idx_user_roles_genre）：新库不会自带，清理断言要有判别力必须先把它造出来。
// 先确保 user_roles 表已存在，并清掉会阻碍唯一索引建立的重复 genre 行。
func createLegacyGenreUniqueIndex(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.NoError(t, migrate(context.Background()))
	if db.Migrator().HasIndex(&model.UserRole{}, "idx_user_roles_genre") {
		return
	}
	clearUserRoleRowsForLegacyIndex(t, db)
	require.NoError(t, db.Migrator().CreateIndex(&legacyUserRole{}, "Genre"), "手工建出遗留单列索引")
	require.True(t, db.Migrator().HasIndex(&model.UserRole{}, "idx_user_roles_genre"), "构造自证：遗留单列索引已存在")
}

// TestUserRoleUserIDIndexSurvivesMigrate user_roles 按用户列的普通索引
// idx_user_roles_user_id：迁移后存在、遗留单列索引已清理、重复迁移不丢。
// 该索引与遗留索引清理清单里的旧索引同名，清单不同步收缩就会每次启动建了又删。
func TestUserRoleUserIDIndexSurvivesMigrate(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get("platform")

	createLegacyGenreUniqueIndex(t, db)

	require.NoError(t, migrate(ctx))
	assert.True(t, db.Migrator().HasIndex(&model.UserRole{}, "idx_user_roles_user_id"), "迁移后按用户列的索引应存在")
	assert.False(t, db.Migrator().HasIndex(&model.UserRole{}, "idx_user_roles_genre"), "遗留单列索引应被清理")
	require.NoError(t, migrate(ctx)) // 第二次启动
	assert.True(t, db.Migrator().HasIndex(&model.UserRole{}, "idx_user_roles_user_id"), "重复迁移不得删除按用户列的索引")
	assert.False(t, db.Migrator().HasIndex(&model.UserRole{}, "idx_user_roles_genre"), "重复迁移后遗留单列索引仍不应存在")
}

// TestUserRoleLegacyUniqueIndexUpgradePath 存量库升级路径：库内留着遗留的
// genre 单列唯一索引（每角色全系统仅一用户）时，迁移须先删掉它，升级后两个
// 用户才都能持有同一角色。索引留着则第二条角色行被唯一约束拒绝。
func TestUserRoleLegacyUniqueIndexUpgradePath(t *testing.T) {
	ctx := context.Background()
	db, err := global.Database().Get("platform")
	require.NoError(t, err)

	createLegacyGenreUniqueIndex(t, db)

	accountA := "role-upgrade-test-a@t.com"
	accountB := "role-upgrade-test-b@t.com"
	cleanup := func() {
		for _, acc := range []string{accountA, accountB} {
			var ids []uint
			db.Unscoped().Model(&model.User{}).Where("account = ?", acc).Pluck("id", &ids)
			if len(ids) > 0 {
				db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserRole{})
				db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserStat{})
				db.Unscoped().Where("id IN ?", ids).Delete(&model.User{})
			}
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	require.NoError(t, migrate(ctx))

	pwdHash, err := userutil.Sum("role-upgrade-123")
	require.NoError(t, err)
	for _, acc := range []string{accountA, accountB} {
		require.NoError(t, dao.NewUser().Create(ctx,
			[]int8{int8(RoleSuper)},
			&model.User{Account: acc, Nickname: "索引升级", Password: pwdHash, State: 1, CheckedGenre: uint8(RoleSuper)},
			&model.UserStat{FromPlatformID: attr.UserFromPlatformAccount},
		), "账号 %s 持有 RoleSuper：遗留唯一索引已清理，不应撞唯一约束", acc)
	}

	var cnt int64
	db.Model(&model.UserRole{}).
		Joins("JOIN users ON users.id = user_roles.user_id").
		Where("users.account IN ?", []string{accountA, accountB}).
		Where("user_roles.genre = ?", uint8(RoleSuper)).
		Count(&cnt)
	assert.Equal(t, int64(2), cnt, "升级后两个 RoleSuper 用户应各有一条角色行")
}
