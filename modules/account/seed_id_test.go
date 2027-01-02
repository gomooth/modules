package account

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/gomooth/framework/dbutil/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"server-api/internal/database"
	"server-api/internal/global"
	"server-api/modules/account/internal/model"
)

// 用户 id 1 由种子管理员保留：users 表自增起点不小于 2。该保证在迁移层落位
// （三种数据库各处理一句），与种子是否执行、是否开启自动迁移无关——
// 新建空表迁移后首个自增 id 恒为 2。

// newFreshUserDB 独立空库（sqlite 临时文件），迁移种子与建用户涉及的三表。
func newFreshUserDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "fresh.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, database.AutoMigrateWithComment(db, &model.User{}, "用户表"))
	require.NoError(t, database.AutoMigrateWithComment(db, &model.UserStat{}, "用户统计"))
	require.NoError(t, database.AutoMigrateWithComment(db, &model.UserRole{}, "用户角色"))
	return db
}

// createBareUser 不带主键创建一个用户（自增分配 id）。
func createBareUser(t *testing.T, db *gorm.DB, account string) *model.User {
	t.Helper()
	u := &model.User{Account: account, Nickname: "n", Password: "x", State: 1}
	require.NoError(t, db.Create(u).Error)
	return u
}

// TestFreshUserTableSkipsID1WithoutSeed 空库不跑种子：迁移后创建的第一个用户 id 不是 1。
func TestFreshUserTableSkipsID1WithoutSeed(t *testing.T) {
	db := newFreshUserDB(t)

	u := createBareUser(t, db, "first-user")
	assert.NotEqual(t, uint(1), u.ID, "空库首个用户的 id 不得为 1（id 1 保留给种子管理员）")
}

// TestFreshUserTableSkipsID1AfterSeed 空库跑完种子：种子占 id 1，其后创建的第一个用户 id 不是 1。
func TestFreshUserTableSkipsID1AfterSeed(t *testing.T) {
	db := newFreshUserDB(t)
	require.NoError(t, seedAdmin(db, "seed-admin", "seed-pass-123"))

	u := createBareUser(t, db, "after-seed-user")
	assert.NotEqual(t, uint(1), u.ID, "种子落库后首个新建用户的 id 不得为 1")
}

// TestDerivedDBUserTableSkipsID1 派生库（testhelper 重档配置的数据库）同口径：
// 整模块迁移后空表首个用户 id 不是 1；种子落库后新建用户 id 也不是 1。
func TestDerivedDBUserTableSkipsID1(t *testing.T) {
	db, err := global.Database().Get(dbName())
	require.NoError(t, err)

	// 重建 users 三表（含自增起点的全新建表），隔离既有数据与自增水位
	migrator := db.Migrator()
	for _, table := range []any{&model.UserStat{}, &model.UserRole{}, &model.User{}} {
		if migrator.HasTable(table) {
			require.NoError(t, migrator.DropTable(table))
		}
	}
	require.NoError(t, migrate(context.Background()))
	t.Cleanup(func() {
		assert.NoError(t, db.Unscoped().Where("account IN ?",
			[]string{"derived-first", "derived-after-seed"}).Delete(&model.User{}).Error)
		assert.NoError(t, migrate(context.Background()))
	})

	first := createBareUser(t, db, "derived-first")
	assert.NotEqual(t, uint(1), first.ID, "空表迁移后首个用户 id 不得为 1")

	require.NoError(t, seedAdmin(db, "seed-admin", "seed-pass-123"))
	after := createBareUser(t, db, "derived-after-seed")
	assert.NotEqual(t, uint(1), after.ID, "种子落库后新建用户 id 不得为 1")
}
