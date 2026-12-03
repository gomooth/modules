package dao

import (
	"context"

	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/utils/userutil"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"log"
	"os"
	"testing"

	"server-api/modules/account/internal/filter"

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

// TestVWUserPaginateAccountLike filter 查询构造（风险位补位）：零值
// 不筛选、AccountLike 模糊命中（buildFilter 拼接路径的真实行为断言）。
func TestVWUserPaginateAccountLike(t *testing.T) {
	ctx := context.Background()
	acc1, acc2 := "filter-like-a@t.com", "filter-like-b@t.com"
	for _, acc := range []string{acc1, acc2} {
		db, _ := global.Database().Get("platform")
		db.Unscoped().Where("account = ?", acc).Delete(&model.User{})
	}
	t.Cleanup(func() {
		db, _ := global.Database().Get("platform")
		db.Unscoped().Where("account IN ?", []string{acc1, acc2}).Delete(&model.User{})
	})
	pwd, err := userutil.Sum("filter-pass-123")
	require.NoError(t, err)
	require.NoError(t, NewUser().Create(ctx, []int8{int8(attr.RoleUser)},
		&model.User{Account: acc1, Nickname: "过滤A", Password: pwd, State: 1}, &model.UserStat{}))
	require.NoError(t, NewUser().Create(ctx, []int8{int8(attr.RoleUser)},
		&model.User{Account: acc2, Nickname: "过滤B", Password: pwd, State: 1}, &model.UserStat{}))

	// 零值 filter：全量（两条都见）
	recs, total, err := NewVWUser().Paginate(ctx, dbquery.NewQuery(filter.User{}))
	require.NoError(t, err)
	assert.GreaterOrEqual(t, int(total), 2, "零值 filter 不筛选")

	// AccountLike 模糊：只命中 like-a
	recs, _, err = NewVWUser().Paginate(ctx, dbquery.NewQuery(filter.User{AccountLike: "filter-like-a"}))
	require.NoError(t, err)
	assert.Len(t, recs, 1, "AccountLike 模糊命中唯一")
	if len(recs) == 1 {
		assert.Equal(t, acc1, recs[0].Account)
	}
}

// TestUpdateRejectsEmptyGenres Update 空角色列表拒绝（DAO 层防线）：
// Update 事务是「全删角色 + 插入新集」，空切片直通即提交成功余 0 行
// （角色静默清空）——与 Create 同口径在入口拒绝。
func TestUpdateRejectsEmptyGenres(t *testing.T) {
	ctx := context.Background()
	account := "update-empty-genres"
	db, err := global.Database().Get(DBName())
	require.NoError(t, err)
	db.Unscoped().Where("account = ?", account).Delete(&model.User{})

	u := &model.User{Account: account, Nickname: "空角色拒绝", Password: "x", State: 1}
	require.NoError(t, db.Create(u).Error)
	require.NoError(t, db.Create(&model.UserRole{Genre: uint8(attr.RoleUser), UserID: u.ID}).Error)
	t.Cleanup(func() {
		db.Unscoped().Where("user_id = ?", u.ID).Delete(&model.UserRole{})
		db.Unscoped().Where("account = ?", account).Delete(&model.User{})
	})

	err = NewUser().Update(ctx, u, []int8{})
	assert.True(t, xerror.IsXCode(err, xcode.DBRequestParamError),
		"空角色列表应在 DAO 层拒绝（DBRequestParamError），实际: %v", err)

	var n int64
	require.NoError(t, db.Model(&model.UserRole{}).Where("user_id = ?", u.ID).Count(&n).Error)
	assert.EqualValues(t, 1, n, "拒绝后既有角色不得被清空")
}
