package dao

import (
	"context"
	"errors"
	"log"
	"os"
	"testing"
	"time"

	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/utils/userutil"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/filter"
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
// 不筛选、AccountLike 模糊命中与通配符按字面匹配（buildFilter 拼接路径的
// 真实行为断言——用户输入的 % 与 _ 不得展开为通配符）。
func TestVWUserPaginateAccountLike(t *testing.T) {
	ctx := context.Background()
	acc1, acc2 := "filter-like-a@t.com", "filter-like-b@t.com"
	accPct, accUnder := "filter-like-%x@t.com", "filter-like-_x@t.com"
	for _, acc := range []string{acc1, acc2, accPct, accUnder} {
		db, _ := global.Database().Get("platform")
		db.Unscoped().Where("account = ?", acc).Delete(&model.User{})
	}
	t.Cleanup(func() {
		db, _ := global.Database().Get("platform")
		db.Unscoped().Where("account IN ?", []string{acc1, acc2, accPct, accUnder}).Delete(&model.User{})
	})
	pwd, err := userutil.Sum("filter-pass-123")
	require.NoError(t, err)
	require.NoError(t, NewUser().Create(ctx, []int8{int8(attr.RoleUser)},
		&model.User{Account: acc1, Nickname: "过滤A", Password: pwd, State: 1}, &model.UserStat{}))
	require.NoError(t, NewUser().Create(ctx, []int8{int8(attr.RoleUser)},
		&model.User{Account: acc2, Nickname: "过滤B", Password: pwd, State: 1}, &model.UserStat{}))
	require.NoError(t, NewUser().Create(ctx, []int8{int8(attr.RoleUser)},
		&model.User{Account: accPct, Nickname: "过滤百分号", Password: pwd, State: 1}, &model.UserStat{}))
	require.NoError(t, NewUser().Create(ctx, []int8{int8(attr.RoleUser)},
		&model.User{Account: accUnder, Nickname: "过滤下划线", Password: pwd, State: 1}, &model.UserStat{}))

	// 零值 filter：全量（两条都见）
	_, total, err := NewVWUser().Paginate(ctx, dbquery.NewQuery(filter.User{}))
	require.NoError(t, err)
	assert.GreaterOrEqual(t, int(total), 2, "零值 filter 不筛选")

	// AccountLike 模糊：只命中 like-a
	recs, _, err := NewVWUser().Paginate(ctx, dbquery.NewQuery(filter.User{AccountLike: "filter-like-a"}))
	require.NoError(t, err)
	assert.Len(t, recs, 1, "AccountLike 模糊命中唯一")
	if len(recs) == 1 {
		assert.Equal(t, acc1, recs[0].Account)
	}

	// AccountLike 含 %：按字面匹配，只命中账号含字面 % 的那个
	// （此前未转义，% 为通配符——"filter-like-%" 等价 "%filter-like-%%" 即全表）
	recs, _, err = NewVWUser().Paginate(ctx, dbquery.NewQuery(filter.User{AccountLike: "filter-like-%"}))
	require.NoError(t, err)
	assert.Len(t, recs, 1, "AccountLike 含 % 应按字面匹配，只命中含字面 % 的账号")
	if len(recs) == 1 {
		assert.Equal(t, accPct, recs[0].Account)
	}

	// AccountLike 含 _：按字面匹配，只命中账号含字面 _ 的那个（此前 _ 展开为任意单字符）
	recs, _, err = NewVWUser().Paginate(ctx, dbquery.NewQuery(filter.User{AccountLike: "filter-like-_"}))
	require.NoError(t, err)
	assert.Len(t, recs, 1, "AccountLike 含 _ 应按字面匹配，只命中含字面 _ 的账号")
	if len(recs) == 1 {
		assert.Equal(t, accUnder, recs[0].Account)
	}

	// 普通模糊不受转义影响：四条夹具全部命中
	recs, _, err = NewVWUser().Paginate(ctx, dbquery.NewQuery(filter.User{AccountLike: "filter-like-"}))
	require.NoError(t, err)
	assert.Len(t, recs, 4, "AccountLike 普通模糊应命中全部四条夹具")
}

// TestUpdateRejectsEmptyGenres Update 空角色列表拒绝（DAO 层防线）：
// 角色按目标集差集同步，空切片直通即提交成功余 0 行（角色静默清空）——
// 与 Create 同口径在入口拒绝。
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

	err = NewUser().Update(ctx, u.ID, UserChanges{Account: account, Nickname: "空角色拒绝"}, []int8{})
	assert.True(t, xerror.IsXCode(err, xcode.DBRequestParamError),
		"空角色列表应在 DAO 层拒绝（DBRequestParamError），实际: %v", err)

	var n int64
	require.NoError(t, db.Model(&model.UserRole{}).Where("user_id = ?", u.ID).Count(&n).Error)
	assert.EqualValues(t, 1, n, "拒绝后既有角色不得被清空")
}

// cleanupUserRowsByAccount 按账号硬删用户及其角色、统计行
// （users / user_roles / user_stats 三表 Unscoped）。
func cleanupUserRowsByAccount(account string) {
	db, _ := global.Database().Get(DBName())
	var ids []uint
	db.Unscoped().Model(&model.User{}).Where("account = ?", account).Pluck("id", &ids)
	if len(ids) > 0 {
		db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserStat{})
		db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserRole{})
		db.Unscoped().Where("id IN ?", ids).Delete(&model.User{})
	}
}

// 修改角色集时已存在的绑定保留（主键不变）。
func TestUpdateKeepsRoleRowIDs(t *testing.T) {
	ctx := context.Background()
	record := &model.User{Account: "upd-keep-1", Nickname: "n", Password: "x", State: 1}
	require.NoError(t, NewUser().Create(ctx, []int8{int8(attr.RoleSuper)}, record,
		&model.UserStat{FromPlatformID: attr.UserFromPlatformAccount}))
	t.Cleanup(func() { cleanupUserRowsByAccount(record.Account) })

	db, _ := global.Database().Get("platform")
	var before model.UserRole
	require.NoError(t, db.Where("user_id = ?", record.ID).First(&before).Error)

	require.NoError(t, NewUser().Update(ctx, record.ID, UserChanges{Account: record.Account, Nickname: "n", State: 1}, []int8{int8(attr.RoleSuper)}))

	var after model.UserRole
	require.NoError(t, db.Where("user_id = ?", record.ID).First(&after).Error)
	assert.Equal(t, before.ID, after.ID, "角色集未变时角色行主键应保持")
}

// 修改角色集时被移除的角色行硬删（Unscoped 下不残留）。
func TestUpdateDropsRemovedRole(t *testing.T) {
	ctx := context.Background()
	record := &model.User{Account: "upd-drop-1", Nickname: "n", Password: "x", State: 1}
	require.NoError(t, NewUser().Create(ctx, []int8{int8(attr.RoleSuper)}, record,
		&model.UserStat{FromPlatformID: attr.UserFromPlatformAccount}))
	t.Cleanup(func() { cleanupUserRowsByAccount(record.Account) })

	require.NoError(t, NewUser().Update(ctx, record.ID, UserChanges{Account: record.Account, Nickname: "n", State: 1}, []int8{int8(attr.RoleUser)}))

	db, _ := global.Database().Get("platform")
	var n int64
	require.NoError(t, db.Unscoped().Model(&model.UserRole{}).
		Where("user_id = ? AND genre = ?", record.ID, uint8(attr.RoleSuper)).Count(&n).Error)
	assert.Zero(t, n, "被移除的超管角色行应硬删")
	require.NoError(t, db.Unscoped().Model(&model.UserRole{}).
		Where("user_id = ? AND genre = ?", record.ID, uint8(attr.RoleUser)).Count(&n).Error)
	assert.EqualValues(t, 1, n, "普通用户角色行应恰 1 条")
}

// 目标角色集对应的角色行已软删：被替换为新的有效行（默认 scope 下恰 1 条）。
func TestUpdateReplacesSoftDeletedRoleRow(t *testing.T) {
	ctx := context.Background()
	record := &model.User{Account: "upd-softdel-1", Nickname: "n", Password: "x", State: 1}
	require.NoError(t, NewUser().Create(ctx, []int8{int8(attr.RoleSuper)}, record,
		&model.UserStat{FromPlatformID: attr.UserFromPlatformAccount}))
	t.Cleanup(func() { cleanupUserRowsByAccount(record.Account) })

	db, _ := global.Database().Get("platform")
	require.NoError(t, db.Model(&model.UserRole{}).
		Where("user_id = ?", record.ID).Update("deleted_at", time.Now()).Error)

	require.NoError(t, NewUser().Update(ctx, record.ID, UserChanges{Account: record.Account, Nickname: "n", State: 1}, []int8{int8(attr.RoleSuper)}))

	var n int64
	require.NoError(t, db.Model(&model.UserRole{}).
		Where("user_id = ? AND genre = ?", record.ID, uint8(attr.RoleSuper)).Count(&n).Error)
	assert.EqualValues(t, 1, n, "默认 scope 下超管角色行应恰 1 条")
}

// seedColumnUpdateUser 建一个有效状态的普通用户（password 为明文，夹具内
// 哈希后入库），用后按账号清理三表，返回主键。
func seedColumnUpdateUser(t *testing.T, account, password string) uint {
	t.Helper()
	ctx := context.Background()
	cleanupUserRowsByAccount(account)
	t.Cleanup(func() { cleanupUserRowsByAccount(account) })

	hash, err := userutil.Sum(password)
	require.NoError(t, err)
	record := &model.User{Account: account, Nickname: "按列更新", Password: hash, State: 1}
	require.NoError(t, NewUser().Create(ctx, []int8{int8(attr.RoleUser)}, record,
		&model.UserStat{FromPlatformID: attr.UserFromPlatformAccount}))
	return record.ID
}

// backdateUpdatedAt 把行的 updated_at 拨旧一小时，返回拨旧后的时刻作为后续
// 断言的基准。建行时刻距断言时刻只有几百毫秒，不拨旧则「按列更新自动维护
// updated_at」的断言恒通过、没有判别力。UpdateColumn 置 SkipHooks，gorm
// 不会把该列改回当前。MySQL 的时间列另有库层 ON UPDATE CURRENT_TIMESTAMP
// 兜底，断言对「gorm 一侧不维护」只有在没有该兜底的驱动（sqlite 等）上才可判别。
func backdateUpdatedAt(t *testing.T, id uint) time.Time {
	t.Helper()
	db, err := global.Database().Get(DBName())
	require.NoError(t, err)
	backdated := time.Now().Add(-time.Hour)
	res := db.Model(&model.User{}).Where("id = ?", id).UpdateColumn("updated_at", backdated)
	require.NoError(t, res.Error)
	require.EqualValues(t, 1, res.RowsAffected, "拨旧 updated_at 应命中 1 行")
	return backdated
}

// assertUpdatedAtRefreshed 断言按列更新把 updated_at 维护到了拨旧时刻之后
// （至少晚 30 分钟）；不维护则值停在拨旧处。基准取拨旧时刻而不是 time.Now()：
// 与墙钟比距离（几秒容差）时，被测更新在竞态检测与负载下耗时超过容差，就会
// 在更新成功的情况下假红。
func assertUpdatedAtRefreshed(t *testing.T, updated, backdated time.Time, msg string) {
	t.Helper()
	assert.GreaterOrEqual(t, updated.Sub(backdated), 30*time.Minute, msg)
}

// 登录链落审计只写最后登录时间与 IP：登录入口读出整行快照后，窗口内并发
// 的封禁与改密不得被旧快照写回（确定性交错，不开协程）；落审计与改密都会
// 把拨旧的 updated_at 维护回当前。
func TestUpdateLoginAuditDoesNotWriteBackStaleRow(t *testing.T) {
	ctx := context.Background()
	db, err := global.Database().Get(DBName())
	require.NoError(t, err)

	id := seedColumnUpdateUser(t, "login-audit-stale", "old-pass-123")

	snapshot, err := NewVWUser().First(ctx, id) // 登录入口的整行快照
	require.NoError(t, err)

	// 窗口内的并发写（封禁 + 改密），均须无错
	require.NoError(t, NewUser().Update(ctx, id,
		UserChanges{Account: "login-audit-stale", Nickname: "按列更新", State: -1}, []int8{int8(attr.RoleUser)}))
	newHash, err := userutil.Sum("new-pass-123")
	require.NoError(t, err)
	backdated := backdateUpdatedAt(t, id)
	require.NoError(t, NewUser().UpdatePassword(ctx, id, newHash))
	var afterPwd model.User
	require.NoError(t, db.Where("id = ?", id).First(&afterPwd).Error)
	assertUpdatedAtRefreshed(t, afterPwd.UpdatedAt, backdated, "改密应自动维护 updated_at")

	// 登录链落审计
	backdated = backdateUpdatedAt(t, id)
	at := time.Now()
	require.NoError(t, NewUser().UpdateLoginAudit(ctx, snapshot.ID, at, "203.0.113.7"))

	var got model.User
	require.NoError(t, db.Where("id = ?", id).First(&got).Error)

	assert.EqualValues(t, -1, got.State, "并发封禁不得被登录链写回为有效")
	require.True(t, userutil.Check("new-pass-123", got.Password), "并发改密不得被登录链写回旧密码")
	assert.Equal(t, "203.0.113.7", got.LastLoginIP, "最后登录 IP 应写入")
	require.NotNil(t, got.LastLoginAt)
	assert.WithinDuration(t, at, *got.LastLoginAt, 5*time.Second, "最后登录时间应写入")
	assertUpdatedAtRefreshed(t, got.UpdatedAt, backdated, "按列更新应自动维护 updated_at")
	assert.Equal(t, "按列更新", got.Nickname, "登录链不得改动资料列")
}

// 修改用户只写资料列与角色行：登录审计列原样保留，变更集密码留空即不改密、
// 填写即改密；每次更新都把拨旧的 updated_at 维护回当前。
func TestUpdateLeavesLoginAuditColumnsUntouched(t *testing.T) {
	ctx := context.Background()
	db, err := global.Database().Get(DBName())
	require.NoError(t, err)

	id := seedColumnUpdateUser(t, "modify-audit-keep", "old-pass-123")
	at := time.Now()
	require.NoError(t, NewUser().UpdateLoginAudit(ctx, id, at, "198.51.100.9"))

	keep := UserChanges{Account: "modify-audit-keep", Nickname: "改后昵称", AvatarURL: "/a.png",
		State: 1, CheckedGenre: uint8(attr.RoleUser)}
	backdated := backdateUpdatedAt(t, id)
	require.NoError(t, NewUser().Update(ctx, id, keep, []int8{int8(attr.RoleUser)}))

	var got model.User
	require.NoError(t, db.Where("id = ?", id).First(&got).Error)

	assert.Equal(t, "改后昵称", got.Nickname)
	assert.Equal(t, "198.51.100.9", got.LastLoginIP, "修改资料不得写回登录审计列")
	assert.WithinDuration(t, at, *got.LastLoginAt, 5*time.Second)
	require.True(t, userutil.Check("old-pass-123", got.Password), "Password 留空不得改密")
	assertUpdatedAtRefreshed(t, got.UpdatedAt, backdated, "修改资料应自动维护 updated_at")

	keep.Password, err = userutil.Sum("new-pass-123")
	require.NoError(t, err)
	backdated = backdateUpdatedAt(t, id)
	require.NoError(t, NewUser().Update(ctx, id, keep, []int8{int8(attr.RoleUser)}))

	require.NoError(t, db.Where("id = ?", id).First(&got).Error)

	require.True(t, userutil.Check("new-pass-123", got.Password), "填写 Password 应更新密码")
	assert.Equal(t, "198.51.100.9", got.LastLoginIP, "改密同样不得写回登录审计列")
	assertUpdatedAtRefreshed(t, got.UpdatedAt, backdated, "带密码修改资料应自动维护 updated_at")
}

// TestUpdateEmailColumn 邮箱列三态落库：Email=nil 不写列（原值保留）、
// 指针空串清空、指针非空覆盖。
func TestUpdateEmailColumn(t *testing.T) {
	ctx := context.Background()
	account := "email-column-upd"
	cleanupUserRowsByAccount(account)
	t.Cleanup(func() { cleanupUserRowsByAccount(account) })

	record := &model.User{Account: account, Nickname: "邮箱列", Password: "x", State: 1, Email: "a@b.com"}
	require.NoError(t, NewUser().Create(ctx, []int8{int8(attr.RoleUser)}, record,
		&model.UserStat{FromPlatformID: attr.UserFromPlatformAccount}))
	db, err := global.Database().Get(DBName())
	require.NoError(t, err)
	changes := UserChanges{Account: account, Nickname: "邮箱列", State: 1, CheckedGenre: uint8(attr.RoleUser)}

	// Email=nil：不写列，既有邮箱保留
	require.NoError(t, NewUser().Update(ctx, record.ID, changes, []int8{int8(attr.RoleUser)}))
	var got model.User
	require.NoError(t, db.Where("id = ?", record.ID).First(&got).Error)
	assert.Equal(t, "a@b.com", got.Email, "Email=nil 不得改动既有邮箱")

	// 指针空串：清空
	empty := ""
	changes.Email = &empty
	require.NoError(t, NewUser().Update(ctx, record.ID, changes, []int8{int8(attr.RoleUser)}))
	require.NoError(t, db.Where("id = ?", record.ID).First(&got).Error)
	assert.Empty(t, got.Email, "Email 指向空串应清空邮箱列")

	// 指针非空：覆盖
	next := "c@d.com"
	changes.Email = &next
	require.NoError(t, NewUser().Update(ctx, record.ID, changes, []int8{int8(attr.RoleUser)}))
	require.NoError(t, db.Where("id = ?", record.ID).First(&got).Error)
	assert.Equal(t, "c@d.com", got.Email, "Email 指向非空值应覆盖邮箱列")
}

// 按列更新方法的入参防线：主键为空拒绝、空密码拒绝。
func TestColumnUpdateRejectsInvalidInput(t *testing.T) {
	ctx := context.Background()

	err := NewUser().Update(ctx, 0, UserChanges{Account: "x"}, []int8{int8(attr.RoleUser)})
	assert.True(t, xerror.IsXCode(err, xcode.DBRecordNotFound), "主键为空应拒绝，实际: %v", err)

	err = NewUser().UpdateLoginAudit(ctx, 0, time.Now(), "203.0.113.7")
	assert.True(t, xerror.IsXCode(err, xcode.DBRecordNotFound), "主键为空应拒绝，实际: %v", err)

	err = NewUser().UpdatePassword(ctx, 0, "hash")
	assert.True(t, xerror.IsXCode(err, xcode.DBRecordNotFound), "主键为空应拒绝，实际: %v", err)

	err = NewUser().UpdatePassword(ctx, 1, "")
	assert.True(t, xerror.IsXCode(err, xcode.DBRequestParamError), "空密码应拒绝，实际: %v", err)
}

// TestSoftDeleteAndAccountExistsUnscoped 软删与含软删行的账号占用查询：软删后
// 默认 scope 读不到（DBRecordNotFound），AccountExistsUnscoped 仍计入侵——
// users.account 唯一索引不因软删释放，账号占用判定必须跨软删行（否则同账号
// 重建会撞唯一键）。
func TestSoftDeleteAndAccountExistsUnscoped(t *testing.T) {
	ctx := context.Background()
	account := "softdel-exists-1"
	cleanupUserRowsByAccount(account)
	t.Cleanup(func() { cleanupUserRowsByAccount(account) })

	record := &model.User{Account: account, Nickname: "软删", Password: "x", State: 1}
	require.NoError(t, NewUser().Create(ctx, []int8{int8(attr.RoleUser)}, record,
		&model.UserStat{FromPlatformID: attr.UserFromPlatformAccount}))

	// 软删前：默认 scope 可读，占用为真
	_, err := NewVWUser().First(ctx, record.ID)
	require.NoError(t, err)
	exists, err := NewUser().AccountExistsUnscoped(ctx, account)
	require.NoError(t, err)
	assert.True(t, exists, "存在的账号应判占用")

	require.NoError(t, NewUser().SoftDelete(ctx, record.ID))

	_, err = NewVWUser().First(ctx, record.ID)
	assert.True(t, xerror.IsXCode(err, xcode.DBRecordNotFound), "软删后默认 scope 应读不到，实际: %v", err)

	exists, err = NewUser().AccountExistsUnscoped(ctx, account)
	require.NoError(t, err)
	assert.True(t, exists, "软删行应计入账号占用（Unscoped）")

	// 不存在的账号 → 不占用
	exists, err = NewUser().AccountExistsUnscoped(ctx, "softdel-exists-none")
	require.NoError(t, err)
	assert.False(t, exists, "不存在的账号不应判占用")

	// 主键为空拒绝
	err = NewUser().SoftDelete(ctx, 0)
	assert.True(t, xerror.IsXCode(err, xcode.DBRecordNotFound), "主键为空应拒绝，实际: %v", err)
}

// TestIsUniqueConstraintErrDialects 唯一约束冲突识别跨方言：MySQL（Duplicate
// entry）、SQLite（UNIQUE constraint failed）、PostgreSQL（duplicate key /
// SQLSTATE 23505）三形态均判真且大小写不敏感；其它错误与 nil 判假。
func TestIsUniqueConstraintErrDialects(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"mysql", errors.New("Duplicate entry 'x' for key 'users.account'"), true},
		{"sqlite", errors.New("UNIQUE constraint failed: users.account"), true},
		{"postgres", errors.New("ERROR: duplicate key value violates unique constraint (SQLSTATE 23505)"), true},
		{"postgres sqlstate only", errors.New("sqlstate: 23505"), true},
		{"lowercase normalized", errors.New("duplicate entry"), true},
		{"wrapped by dao", xerror.WrapWithXCode(errors.New("Error 1062: Duplicate entry 'x' for key 'users.account'"), xcode.DBFailed), true},
		{"wrapped other", xerror.WrapWithXCode(errors.New("connection refused"), xcode.DBFailed), false},
		{"other", errors.New("other"), false},
		{"nil", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, IsUniqueConstraintErr(c.err), "err=%v", c.err)
		})
	}
}

// TestUpdateEmailIfBlank 空邮箱定向补填：空邮箱写入且读回等于入参；已有邮箱
// 零写入（返回 false，原值保留）；入参缺漏拒绝。
func TestUpdateEmailIfBlank(t *testing.T) {
	ctx := context.Background()
	account := "oidc-email-blank"
	cleanupUserRowsByAccount(account)
	t.Cleanup(func() { cleanupUserRowsByAccount(account) })

	record := &model.User{Account: account, Nickname: "补邮箱", Password: "x", State: 1}
	require.NoError(t, NewUser().Create(ctx, []int8{int8(attr.RoleUser)}, record,
		&model.UserStat{FromPlatformID: attr.UserFromPlatformAccount}))
	db, err := global.Database().Get(DBName())
	require.NoError(t, err)

	// 空邮箱 → 补填成功，读回等于入参
	wrote, err := NewUser().UpdateEmailIfBlank(ctx, record.ID, "fill@t.com")
	require.NoError(t, err)
	assert.True(t, wrote, "空邮箱应补填成功")
	var got model.User
	require.NoError(t, db.Where("id = ?", record.ID).First(&got).Error)
	assert.Equal(t, "fill@t.com", got.Email, "补填后邮箱应等于入参")

	// 已有邮箱 → 零写入（false），原值保留
	wrote, err = NewUser().UpdateEmailIfBlank(ctx, record.ID, "other@t.com")
	require.NoError(t, err)
	assert.False(t, wrote, "已有邮箱不得再写")
	require.NoError(t, db.Where("id = ?", record.ID).First(&got).Error)
	assert.Equal(t, "fill@t.com", got.Email, "已有邮箱应原样保留")

	// 入参缺漏拒绝
	_, err = NewUser().UpdateEmailIfBlank(ctx, 0, "a@t.com")
	assert.True(t, xerror.IsXCode(err, xcode.DBRequestParamError), "主键为空应拒绝，实际: %v", err)
	_, err = NewUser().UpdateEmailIfBlank(ctx, record.ID, "")
	assert.True(t, xerror.IsXCode(err, xcode.DBRequestParamError), "空邮箱入参应拒绝，实际: %v", err)
}

// TestSoftDeleteCascadeOIDC 级联软删：用户与其 OIDC 绑定行同事务软删
// （Unscoped 下两行 DeletedAt 均置位）；无绑定用户照常软删；主键为空拒绝。
func TestSoftDeleteCascadeOIDC(t *testing.T) {
	ctx := context.Background()
	account := "oidc-cascade-del"
	cleanupUserRowsByAccount(account)
	t.Cleanup(func() { cleanupUserRowsByAccount(account) })

	record := &model.User{Account: account, Nickname: "级联删", Password: "x", State: 1}
	require.NoError(t, NewUser().Create(ctx, []int8{int8(attr.RoleUser)}, record,
		&model.UserStat{FromPlatformID: attr.UserFromPlatformAccount}))
	db, err := global.Database().Get(DBName())
	require.NoError(t, err)

	const providerID = uint(9601)
	bind := &model.OIDCAccountBind{ProviderID: providerID, UserID: record.ID, Subject: "subject-cascade-x"}
	require.NoError(t, db.Create(bind).Error)
	t.Cleanup(func() {
		db.Unscoped().Where("provider_id = ?", providerID).Delete(&model.OIDCAccountBind{})
	})

	require.NoError(t, NewUser().SoftDeleteCascadeOIDC(ctx, record.ID))

	var gotUser model.User
	require.NoError(t, db.Unscoped().Where("id = ?", record.ID).First(&gotUser).Error)
	assert.True(t, gotUser.DeletedAt.Valid, "用户应已软删")
	var gotBind model.OIDCAccountBind
	require.NoError(t, db.Unscoped().Where("id = ?", bind.ID).First(&gotBind).Error)
	assert.True(t, gotBind.DeletedAt.Valid, "绑定行应随用户级联软删")

	// 无绑定用户照常软删
	solo := &model.User{Account: "oidc-cascade-solo", Nickname: "无绑定", Password: "x", State: 1}
	require.NoError(t, NewUser().Create(ctx, []int8{int8(attr.RoleUser)}, solo,
		&model.UserStat{FromPlatformID: attr.UserFromPlatformAccount}))
	t.Cleanup(func() { cleanupUserRowsByAccount("oidc-cascade-solo") })
	require.NoError(t, NewUser().SoftDeleteCascadeOIDC(ctx, solo.ID))
	var gotSolo model.User
	require.NoError(t, db.Unscoped().Where("id = ?", solo.ID).First(&gotSolo).Error)
	assert.True(t, gotSolo.DeletedAt.Valid, "无绑定用户应照常软删")

	// 主键为空拒绝
	err = NewUser().SoftDeleteCascadeOIDC(ctx, 0)
	assert.True(t, xerror.IsXCode(err, xcode.DBRequestParamError), "主键为空应拒绝，实际: %v", err)
}
