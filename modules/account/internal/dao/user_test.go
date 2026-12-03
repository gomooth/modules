package dao

import (
	"context"
	"log"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/model"
	"server-api/testhelper"
)

// TestMain 手写形态（先例：含建表前置——RunMain 无 init 钩子）。进程
// 隔离派生库为空库，表存在假设不再成立——包级统一自建（helper 收敛
// 三处清单）。无数据库时跳过整包。
func TestMain(m *testing.M) {
	if err := testhelper.SetupTestWithDB(); err != nil {
		log.Printf("skip %s tests: setup failed: %v", "dao", err)
		os.Exit(0)
	}
	SetupAccountTablesForTest()
	code := m.Run()
	testhelper.Cleanup()
	os.Exit(code)
}

// TestCreateAndBindThirdUser_ReviveSoftDeletedUser 验证核心修复：
// 当 account 已存在但被软删除时，CreateAndBindThirdUser 应复活原记录（更新字段并清空 deleted_at），
// 而非走 Create 分支导致 account 唯一约束冲突或产生重复记录。
func TestCreateAndBindThirdUser_ReviveSoftDeletedUser(t *testing.T) {
	ctx := context.Background()
	account := "revive_test_user"

	db, _ := global.Database().Get(DBName())

	// 清理历史数据（含软删除），保证测试隔离
	cleanupUser := func() {
		var ids []uint
		db.Unscoped().Model(&model.User{}).Where("account = ?", account).Pluck("id", &ids)
		if len(ids) > 0 {
			db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserStat{})
			db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserRole{})
			db.Unscoped().Where("id IN ?", ids).Delete(&model.User{})
		}
	}
	cleanupUser()
	defer cleanupUser()

	// 1. 先创建一个用户
	original := &model.User{
		Account:  account,
		Nickname: "old_nick",
		Password: "old_pwd",
	}
	originalStat := &model.UserStat{
		FromPlatformID: attr.UserFromPlatformAccount,
	}
	genres := []int8{int8(attr.RoleUser)}
	require.NoError(t, NewUser().Create(ctx, genres, original, originalStat))
	originalID := original.ID
	require.NotZero(t, originalID)

	// 2. 软删除该用户
	require.NoError(t, db.Delete(&model.User{}, originalID).Error)

	// 3. 用同 account 再次调用（复活场景），Account 平台跳过第三方绑定
	revive := &model.User{
		Account:  account,
		Nickname: "new_nick",
		Password: "new_pwd",
	}
	reviveStat := &model.UserStat{
		FromPlatformID: attr.UserFromPlatformAccount,
	}
	err := NewUser().CreateAndBindThirdUser(ctx, genres, revive, reviveStat, 0)
	assert.NoError(t, err)

	// 4. 应复活原记录，而非新建
	assert.Equal(t, originalID, revive.ID, "should revive original record, not create new")

	// 5. DB 中 deleted_at 应为 NULL（已复活），nickname/password 已更新
	var got model.User
	require.NoError(t, db.Unscoped().First(&got, originalID).Error)
	assert.False(t, got.DeletedAt.Valid, "deleted_at should be NULL after revive")
	assert.Equal(t, "new_nick", got.Nickname)
	assert.Equal(t, "new_pwd", got.Password)
}

// TestCreateAndBindThirdUser_CreateNewWhenAbsent 验证 account 不存在时正常新建。
func TestCreateAndBindThirdUser_CreateNewWhenAbsent(t *testing.T) {
	ctx := context.Background()
	account := "create_new_test_user"

	db, _ := global.Database().Get(DBName())

	cleanupUser := func() {
		var ids []uint
		db.Unscoped().Model(&model.User{}).Where("account = ?", account).Pluck("id", &ids)
		if len(ids) > 0 {
			db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserStat{})
			db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserRole{})
			db.Unscoped().Where("id IN ?", ids).Delete(&model.User{})
		}
	}
	cleanupUser()
	defer cleanupUser()

	record := &model.User{
		Account:  account,
		Nickname: "fresh_nick",
		Password: "fresh_pwd",
	}
	stat := &model.UserStat{
		FromPlatformID: attr.UserFromPlatformAccount,
	}
	genres := []int8{int8(attr.RoleUser)}

	err := NewUser().CreateAndBindThirdUser(ctx, genres, record, stat, 0)
	assert.NoError(t, err)
	assert.NotZero(t, record.ID, "should create new record")

	// DB 中确实存在且未被软删除
	var got model.User
	require.NoError(t, db.Unscoped().First(&got, record.ID).Error)
	assert.Equal(t, account, got.Account)
	assert.False(t, got.DeletedAt.Valid)
}
