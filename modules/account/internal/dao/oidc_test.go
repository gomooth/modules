package dao

import (
	"context"
	"testing"

	"github.com/gomooth/framework/dberror"
	"github.com/gomooth/framework/dbquery"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"server-api/internal/database"
	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/filter"
	"server-api/modules/account/internal/model"
)

// setupOIDCTablesForTest OIDC 两表测试自建（幂等）：两表已并入包 TestMain
// 的 SetupAccountTablesForTest 公共清单，本函数保留为用例级幂等自建防御
// （清单漂移或单用例过滤运行时兜底）——模型即 DDL 权威，与 migrate.go 同源。
func setupOIDCTablesForTest(t *testing.T) {
	t.Helper()
	db, err := global.Database().Get(DBName())
	require.NoError(t, err)
	require.NoError(t, database.AutoMigrateWithComment(db, &model.OIDCProvider{}, "OIDC 身份源配置"))
	require.NoError(t, database.AutoMigrateWithComment(db, &model.OIDCAccountBind{}, "OIDC 账号绑定"))
}

// oidcTestDB 取模块测试用连接。
func oidcTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := global.Database().Get(DBName())
	require.NoError(t, err)
	return db
}

// oidcProviderFixture 身份源行构造（必填非空列齐备）。
func oidcProviderFixture(name string) *model.OIDCProvider {
	return &model.OIDCProvider{
		Name:        name,
		DisplayName: "测试身份源",
		IssuerURL:   "https://idp.example.test/realms/main",
		ClientID:    "client-id",
	}
}

// oidcBindFixture 绑定行构造（必填非空列齐备；UserID 由调用方给定）。
func oidcBindFixture(providerID uint, userID uint, subject string) *model.OIDCAccountBind {
	return &model.OIDCAccountBind{
		ProviderID: providerID,
		UserID:     userID,
		Subject:    subject,
		Username:   "sub-user",
	}
}

// TestOIDCProviderNameUniqueRecreatable 验证 uk_oidc_providers_name 全量唯一
// 索引 + DAO 先清软删撞键行：未删行同名拦截、软删后同名可重建且旧死行已清。
func TestOIDCProviderNameUniqueRecreatable(t *testing.T) {
	ctx := context.Background()
	setupOIDCTablesForTest(t)
	db := oidcTestDB(t)

	name := "prov-recreate-x"
	cleanup := func() {
		db.Unscoped().Where("name = ?", name).Delete(&model.OIDCProvider{})
	}
	cleanup()
	defer cleanup()

	d := NewOIDCProvider()
	require.NoError(t, d.Create(ctx, oidcProviderFixture(name)))

	// 未删行同名重建 → 唯一索引拦截
	err := d.Create(ctx, oidcProviderFixture(name))
	require.Error(t, err)
	assert.True(t, dberror.IsDuplicateEntry(err), "未删行同名应命中唯一约束: %v", err)

	// 软删后同名可重建：DAO 先清软删撞键行，重建后同名行（含死行）恰 1 条
	first, err := d.FirstByName(ctx, name)
	require.NoError(t, err)
	deleted, err := d.Delete(ctx, first.ID)
	require.NoError(t, err)
	assert.EqualValues(t, 1, deleted)

	second := oidcProviderFixture(name)
	require.NoError(t, d.Create(ctx, second))

	var n int64
	require.NoError(t, db.Unscoped().Model(&model.OIDCProvider{}).
		Where("name = ?", name).Count(&n).Error)
	assert.EqualValues(t, 1, n, "重建后同名行（含软删行）应恰 1 条——旧死行已被先清")

	got, err := d.FirstByName(ctx, name)
	require.NoError(t, err)
	assert.Equal(t, second.ID, got.ID, "同名应命中软删后重建的新行")
}

// TestOIDCBindUniqueIndexes 验证两条全量唯一索引 + DAO 先清软删撞键行：
// 同 (provider_id, subject) 与同 (provider_id, user_id) 的未删行重复插入均被
// 拦截且 dberror.IsDuplicateEntry 命中，软删后均可重建且死行已清。
func TestOIDCBindUniqueIndexes(t *testing.T) {
	ctx := context.Background()
	setupOIDCTablesForTest(t)
	db := oidcTestDB(t)

	const (
		providerID = uint(9101)
		userA      = uint(9102)
		userB      = uint(9103)
		subject    = "subject-recreate-x"
	)
	cleanup := func() {
		db.Unscoped().Where("provider_id = ?", providerID).Delete(&model.OIDCAccountBind{})
	}
	cleanup()
	defer cleanup()

	d := NewOIDCAccountBind()
	require.NoError(t, d.Create(ctx, oidcBindFixture(providerID, userA, subject)))

	// 同 (provider_id, subject)：外部身份已被他人占用
	err := d.Create(ctx, oidcBindFixture(providerID, userB, subject))
	require.Error(t, err)
	assert.True(t, dberror.IsDuplicateEntry(err), "同 provider+subject 重复插入应命中唯一约束: %v", err)

	// 同 (provider_id, user_id)：本地用户在该身份源下已绑定
	err = d.Create(ctx, oidcBindFixture(providerID, userA, subject+"-other"))
	require.Error(t, err)
	assert.True(t, dberror.IsDuplicateEntry(err), "同 provider+user 重复插入应命中唯一约束: %v", err)

	// 软删后可重建：DAO 先清软删撞键行，重建后同键行（含死行）恰 1 条
	bind, err := d.FirstByProviderSubject(ctx, providerID, subject)
	require.NoError(t, err)
	_, err = d.Delete(ctx, bind.ID)
	require.NoError(t, err)
	require.NoError(t, d.Create(ctx, oidcBindFixture(providerID, userA, subject)))

	var n int64
	require.NoError(t, db.Unscoped().Model(&model.OIDCAccountBind{}).
		Where("provider_id = ? AND subject = ?", providerID, subject).Count(&n).Error)
	assert.EqualValues(t, 1, n, "重建后 (provider_id, subject) 行（含软删行）应恰 1 条——旧死行已被先清")
}

// TestOIDCCreateKeepsLiveColliderUnique 先清只作用于软删行：活行撞键被唯一
// 索引拦截时，既有活行不得被清理误删（清理 WHERE 限定 deleted_at IS NOT NULL）。
func TestOIDCCreateKeepsLiveColliderUnique(t *testing.T) {
	ctx := context.Background()
	setupOIDCTablesForTest(t)
	db := oidcTestDB(t)

	const (
		providerID = uint(9501)
		userID     = uint(9502)
		subject    = "subject-keep-live-x"
	)
	cleanup := func() {
		db.Unscoped().Where("provider_id = ?", providerID).Delete(&model.OIDCAccountBind{})
	}
	cleanup()
	defer cleanup()

	d := NewOIDCAccountBind()
	require.NoError(t, d.Create(ctx, oidcBindFixture(providerID, userID, subject)))

	// 活行撞键 → 唯一索引拦截
	err := d.Create(ctx, oidcBindFixture(providerID, userID, subject))
	require.Error(t, err)
	assert.True(t, dberror.IsDuplicateEntry(err), "活行撞键应命中唯一约束: %v", err)

	// 既有活行原样保留（未被清理误删）
	var n int64
	require.NoError(t, db.Model(&model.OIDCAccountBind{}).
		Where("provider_id = ? AND subject = ?", providerID, subject).Count(&n).Error)
	assert.EqualValues(t, 1, n, "活行撞键被拦后既有活行不得被清理")
}

// TestOIDCCreateUserAndBindAtomic 验证建号+绑定同事务：四表齐写、ID 回填；
// 绑定撞唯一索引时整事务回滚，不遗留孤儿 users/user_stats/user_roles 行、
// 绑定表按 subject 零残留；预置软删撞键行时先清死行再落新行。
func TestOIDCCreateUserAndBindAtomic(t *testing.T) {
	ctx := context.Background()
	setupOIDCTablesForTest(t)
	db := oidcTestDB(t)

	const providerID = uint(9201)
	account := "oidc_auto_x"
	subject := "subject-atomic-x"
	genres := []int8{int8(attr.RoleUser)}

	cleanup := func() {
		accounts := []string{account, account + "_rb", account + "_prev", account + "_auto"}
		var ids []uint
		db.Unscoped().Model(&model.User{}).Where("account IN ?", accounts).Pluck("id", &ids)
		if len(ids) > 0 {
			db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserStat{})
			db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserRole{})
			db.Unscoped().Where("user_id IN ?", ids).Delete(&model.OIDCAccountBind{})
			db.Unscoped().Where("id IN ?", ids).Delete(&model.User{})
		}
		db.Unscoped().Where("provider_id = ?", providerID).Delete(&model.OIDCAccountBind{})
	}
	cleanup()
	defer cleanup()

	d := NewOIDCAccountBind()

	// 正常路径：users/user_stats/user_roles/oidc_account_binds 同事务齐写
	user := &model.User{Account: account, Nickname: "oidc_new"}
	stat := &model.UserStat{FromPlatformID: attr.UserFromPlatformOIDC}
	bind := oidcBindFixture(providerID, 0, subject)
	require.NoError(t, d.CreateUserAndBind(ctx, user, stat, genres, bind))
	require.NotZero(t, user.ID)
	assert.Equal(t, user.ID, stat.UserID, "user_stats 应回填新建用户 ID")
	assert.Equal(t, user.ID, bind.UserID, "绑定应回填新建用户 ID")

	var statCnt, roleCnt, bindCnt int64
	require.NoError(t, db.Model(&model.UserStat{}).Where("user_id = ?", user.ID).Count(&statCnt).Error)
	require.NoError(t, db.Model(&model.UserRole{}).Where("user_id = ?", user.ID).Count(&roleCnt).Error)
	require.NoError(t, db.Model(&model.OIDCAccountBind{}).Where("id = ?", bind.ID).Count(&bindCnt).Error)
	assert.EqualValues(t, 1, statCnt)
	assert.EqualValues(t, 1, roleCnt)
	assert.EqualValues(t, 1, bindCnt)

	// 回滚路径：绑定撞 (provider_id, subject) 唯一索引 → 整事务回滚
	rolledAccount := account + "_rb"
	rolled := &model.User{Account: rolledAccount, Nickname: "oidc_rb"}
	rolledStat := &model.UserStat{FromPlatformID: attr.UserFromPlatformOIDC}
	conflict := oidcBindFixture(providerID, 0, subject)
	err := d.CreateUserAndBind(ctx, rolled, rolledStat, genres, conflict)
	require.Error(t, err)
	assert.True(t, dberror.IsDuplicateEntry(err), "绑定撞唯一索引应原样报冲突: %v", err)

	var orphans int64
	require.NoError(t, db.Unscoped().Model(&model.User{}).
		Where("account = ?", rolledAccount).Count(&orphans).Error)
	assert.Zero(t, orphans, "回滚后不应遗留孤儿 users 行")
	require.NoError(t, db.Unscoped().Model(&model.UserStat{}).
		Where("user_id = ?", rolled.ID).Count(&orphans).Error)
	assert.Zero(t, orphans, "回滚后不应遗留孤儿 user_stats 行")
	require.NoError(t, db.Unscoped().Model(&model.UserRole{}).
		Where("user_id = ?", rolled.ID).Count(&orphans).Error)
	assert.Zero(t, orphans, "回滚后不应遗留孤儿 user_roles 行")
	require.NoError(t, db.Unscoped().Model(&model.OIDCAccountBind{}).
		Where("provider_id = ? AND subject = ?", providerID, subject).Count(&bindCnt).Error)
	assert.EqualValues(t, 1, bindCnt, "回滚后绑定表按 subject 应零残留（只剩既有活行）")

	// 软删撞键路径：预置一条同 (provider_id, subject) 的软删 bind 行（挂在
	// 另一既有用户上），自动建号须先清死行再落新行
	prevUser := &model.User{Account: account + "_prev", Nickname: "oidc_prev", Password: "x", State: 1}
	require.NoError(t, db.Create(prevUser).Error)
	stale := oidcBindFixture(providerID, prevUser.ID, subject+"-auto")
	require.NoError(t, db.Create(stale).Error)
	require.NoError(t, db.Delete(&model.OIDCAccountBind{}, stale.ID).Error)

	autoUser := &model.User{Account: account + "_auto", Nickname: "oidc_auto2"}
	autoStat := &model.UserStat{FromPlatformID: attr.UserFromPlatformOIDC}
	autoBind := oidcBindFixture(providerID, 0, subject+"-auto")
	require.NoError(t, d.CreateUserAndBind(ctx, autoUser, autoStat, genres, autoBind))

	var staleCnt int64
	require.NoError(t, db.Unscoped().Model(&model.OIDCAccountBind{}).
		Where("provider_id = ? AND subject = ?", providerID, subject+"-auto").Count(&staleCnt).Error)
	assert.EqualValues(t, 1, staleCnt, "自动建号绑定成功后同键行（含软删行）应恰 1 条——死行已被先清")
}

// TestOIDCBindKeywordLiteralMatch 关键词检索按字面匹配：用户输入的 % 与 _
// 不得展开为通配符（EscapeLike 转义 + LIKE ESCAPE 子句，三方言同跑）。
func TestOIDCBindKeywordLiteralMatch(t *testing.T) {
	ctx := context.Background()
	setupOIDCTablesForTest(t)
	db := oidcTestDB(t)

	const providerID = uint(9401)
	accounts := []string{"lit_x@t.com", "lit%x@t.com", "litx@t.com"}
	cleanup := func() {
		var ids []uint
		db.Unscoped().Model(&model.User{}).Where("account IN ?", accounts).Pluck("id", &ids)
		if len(ids) > 0 {
			db.Unscoped().Where("user_id IN ?", ids).Delete(&model.OIDCAccountBind{})
		}
		db.Unscoped().Where("account IN ?", accounts).Delete(&model.User{})
		db.Unscoped().Where("provider_id = ?", providerID).Delete(&model.OIDCAccountBind{})
	}
	cleanup()
	defer cleanup()

	d := NewOIDCAccountBind()
	for _, acc := range accounts {
		u := &model.User{Account: acc, Nickname: "lit-" + acc, Password: "x", State: 1}
		require.NoError(t, db.Create(u).Error)
		require.NoError(t, d.Create(ctx, oidcBindFixture(providerID, u.ID, "subject-lit-"+acc)))
	}

	// keyword 命中的是 users 侧账号，经 bind 行反查账号作断言
	accountOf := func(bind *model.OIDCAccountBind) string {
		var u model.User
		require.NoError(t, db.Where("id = ?", bind.UserID).First(&u).Error)
		return u.Account
	}
	paginate := func(keyword string) ([]*model.OIDCAccountBind, uint) {
		recs, total, err := d.Paginate(ctx, dbquery.NewQuery(
			filter.OIDCBind{ProviderID: providerID, Keyword: keyword},
			dbquery.WithOffsetPage[filter.OIDCBind](0, 10),
		))
		require.NoError(t, err)
		return recs, total
	}

	// "_"：按字面匹配，只命中含字面下划线的账号
	recs, total := paginate("_")
	assert.EqualValues(t, 1, total, "Keyword=\"_\" 应按字面匹配恰 1 条")
	if assert.Len(t, recs, 1) {
		assert.Equal(t, "lit_x@t.com", accountOf(recs[0]), "Keyword=\"_\" 应命中含字面下划线的账号")
	}

	// "%"：按字面匹配，只命中含字面百分号的账号
	recs, total = paginate("%")
	assert.EqualValues(t, 1, total, "Keyword=\"%\" 应按字面匹配恰 1 条")
	if assert.Len(t, recs, 1) {
		assert.Equal(t, "lit%x@t.com", accountOf(recs[0]), "Keyword=\"%\" 应命中含字面百分号的账号")
	}

	// 普通模糊不受转义影响：三条夹具全部命中
	_, total = paginate("lit")
	assert.EqualValues(t, 3, total, "Keyword=\"lit\" 正常模糊应命中全部三条")
}

// TestOIDCBindPaginateDefaultSort 验证绑定分页默认按 id DESC（列表默认
// 倒序，未传排序时由 SortMapping 兜底）。
func TestOIDCBindPaginateDefaultSort(t *testing.T) {
	ctx := context.Background()
	setupOIDCTablesForTest(t)
	db := oidcTestDB(t)

	const providerID = uint(9301)
	cleanup := func() {
		db.Unscoped().Where("provider_id = ?", providerID).Delete(&model.OIDCAccountBind{})
	}
	cleanup()
	defer cleanup()

	d := NewOIDCAccountBind()
	for i, subject := range []string{"s-1", "s-2", "s-3"} {
		require.NoError(t, d.Create(ctx, oidcBindFixture(providerID, uint(9302+i), subject)))
	}

	records, total, err := d.Paginate(ctx, dbquery.NewQuery(
		filter.OIDCBind{ProviderID: providerID},
		dbquery.WithOffsetPage[filter.OIDCBind](0, 10),
	))
	require.NoError(t, err)
	assert.EqualValues(t, 3, total)
	require.Len(t, records, 3)
	assert.Greater(t, records[0].ID, records[1].ID, "默认应按 id 倒序")
	assert.Greater(t, records[1].ID, records[2].ID, "默认应按 id 倒序")
}

// TestOIDCProviderCreatePreservesAutoCreateUserFalse 验证单次 Create 显式关闭
// auto_create_user（&false）时真正落库 false，显式传 &true 落库 true，未传 nil
// 走库缺省 default:true。
func TestOIDCProviderCreatePreservesAutoCreateUserFalse(t *testing.T) {
	ctx := context.Background()
	setupOIDCTablesForTest(t)
	db := oidcTestDB(t)

	names := []string{"prov-autocreate-false", "prov-autocreate-true", "prov-autocreate-nil"}
	cleanup := func() {
		db.Unscoped().Where("name IN (?)", names).Delete(&model.OIDCProvider{})
	}
	cleanup()
	defer cleanup()

	d := NewOIDCProvider()

	// 显式 false：单次 INSERT 直接落库 false
	fVal := false
	pFalse := oidcProviderFixture(names[0])
	pFalse.AutoCreateUser = &fVal
	require.NoError(t, d.Create(ctx, pFalse))
	gotFalse, err := d.First(ctx, pFalse.ID)
	require.NoError(t, err)
	require.NotNil(t, gotFalse.AutoCreateUser)
	assert.False(t, *gotFalse.AutoCreateUser, "单次 Create 显式传 &false 应真正落库 false")
	assert.False(t, gotFalse.ShouldAutoCreateUser())

	// 显式 true：落库 true
	tVal := true
	pTrue := oidcProviderFixture(names[1])
	pTrue.AutoCreateUser = &tVal
	require.NoError(t, d.Create(ctx, pTrue))
	gotTrue, err := d.First(ctx, pTrue.ID)
	require.NoError(t, err)
	require.NotNil(t, gotTrue.AutoCreateUser)
	assert.True(t, *gotTrue.AutoCreateUser)
	assert.True(t, gotTrue.ShouldAutoCreateUser())

	// nil：走库缺省 default:true
	pNil := oidcProviderFixture(names[2])
	require.NoError(t, d.Create(ctx, pNil))
	gotNil, err := d.First(ctx, pNil.ID)
	require.NoError(t, err)
	require.NotNil(t, gotNil.AutoCreateUser)
	assert.True(t, *gotNil.AutoCreateUser, "未指定 AutoCreateUser 时应走库默认 true")
	assert.True(t, gotNil.ShouldAutoCreateUser())
}
