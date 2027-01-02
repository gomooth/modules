package dao

import (
	"context"
	"testing"
	"time"

	"github.com/gomooth/framework/dbquery"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/filter"
	"server-api/modules/account/internal/model"
)

// TestZeroValueDAOReturnsUnavailable 零值 DAO 守卫语义：连接不可达时工厂返回
// 零值 DAO（db/dao/searcher 全 nil），各方法首行按所用字段守卫、报带模块名的
// 「连接不可达」错误，而非 nil deref panic。连接不可达经 Unregister 模拟，
// 用例尾恢复注册——包内其余用例与 -count=2 复跑依赖原连接。
// （工厂路径即真实生产路径：连接未注册/未就绪时 New* 同样落在零值形态。）
func TestZeroValueDAOReturnsUnavailable(t *testing.T) {
	name := DBName()
	db, err := global.Database().Get(name)
	require.NoError(t, err, "TestMain 已装配连接，取用不应失败")
	require.NoError(t, global.Database().Unregister(name))
	t.Cleanup(func() { _ = global.Database().Register(name, db) })

	ctx := context.Background()
	wantUnavailable := func(t *testing.T, err error) {
		require.Error(t, err, "零值 DAO 应报错而非 panic")
		assert.Contains(t, err.Error(), "unavailable", "错误应点名连接不可达")
	}

	t.Run("vw_user", func(t *testing.T) {
		vu := NewVWUser()
		// searcher 承载的查询面
		_, _, err := vu.Paginate(ctx, dbquery.NewQuery(filter.User{}))
		wantUnavailable(t, err)
		_, err = vu.List(ctx, dbquery.NewQuery(filter.User{}))
		wantUnavailable(t, err)
		_, err = vu.All(ctx, dbquery.NewQuery(filter.User{}))
		wantUnavailable(t, err)
		// dao 承载的单条读取
		_, err = vu.First(ctx, 1)
		wantUnavailable(t, err)
		// 原始 db 承载的自定义路径
		_, err = vu.FirstByAccount(ctx, "x")
		wantUnavailable(t, err)
		_, _, err = vu.FirstThirdOpenID(ctx, attr.UserFromPlatformWechat, "app", 1)
		wantUnavailable(t, err)
		_, err = vu.ListRoles(ctx, 1)
		wantUnavailable(t, err)
	})

	t.Run("open_app", func(t *testing.T) {
		oa := NewOpenAPP()
		_, _, err := oa.Paginate(ctx, dbquery.NewQuery(filter.OpenAPP{}))
		wantUnavailable(t, err)
		_, err = oa.List(ctx, dbquery.NewQuery(filter.OpenAPP{}))
		wantUnavailable(t, err)
		_, err = oa.All(ctx, dbquery.NewQuery(filter.OpenAPP{}))
		wantUnavailable(t, err)
		err = oa.Create(ctx, &model.OpenAPP{})
		wantUnavailable(t, err)
		_, err = oa.First(ctx, 1)
		wantUnavailable(t, err)
		err = oa.CreateOrUpdates(ctx, []*model.OpenAPP{{AppID: "a", AppSecret: "s"}})
		wantUnavailable(t, err)
		_, err = oa.FirstByAppID(ctx, "a")
		wantUnavailable(t, err)
		_, err = oa.FirstByOrganization(ctx, 1)
		wantUnavailable(t, err)
	})

	t.Run("oidc_provider", func(t *testing.T) {
		op := NewOIDCProvider()
		_, err := op.List(ctx, dbquery.NewQuery(filter.OIDCProvider{}))
		wantUnavailable(t, err)
		_, err = op.ListEnabled(ctx)
		wantUnavailable(t, err)
		_, err = op.First(ctx, 1)
		wantUnavailable(t, err)
		_, err = op.FirstByName(ctx, "n")
		wantUnavailable(t, err)
		err = op.Create(ctx, &model.OIDCProvider{Name: "n"})
		wantUnavailable(t, err)
		err = op.Save(ctx, &model.OIDCProvider{Name: "n"})
		wantUnavailable(t, err)
		_, err = op.Delete(ctx, 1)
		wantUnavailable(t, err)
		_, err = op.BindCounts(ctx, []uint{1})
		wantUnavailable(t, err)
	})

	t.Run("oidc_account_bind", func(t *testing.T) {
		ob := NewOIDCAccountBind()
		_, _, err := ob.Paginate(ctx, dbquery.NewQuery(filter.OIDCBind{}))
		wantUnavailable(t, err)
		_, err = ob.First(ctx, 1)
		wantUnavailable(t, err)
		_, err = ob.FirstByProviderSubject(ctx, 1, "s")
		wantUnavailable(t, err)
		_, err = ob.FirstByProviderUser(ctx, 1, 1)
		wantUnavailable(t, err)
		_, err = ob.ListByUser(ctx, 1)
		wantUnavailable(t, err)
		_, err = ob.CountByUser(ctx, 1)
		wantUnavailable(t, err)
		_, err = ob.CountByProvider(ctx, 1)
		wantUnavailable(t, err)
		err = ob.Create(ctx, &model.OIDCAccountBind{ProviderID: 1, Subject: "s"})
		wantUnavailable(t, err)
		err = ob.Save(ctx, &model.OIDCAccountBind{ProviderID: 1, Subject: "s"})
		wantUnavailable(t, err)
		_, err = ob.Delete(ctx, 1)
		wantUnavailable(t, err)
		err = ob.CreateUserAndBind(ctx, &model.User{}, &model.UserStat{}, []int8{1}, &model.OIDCAccountBind{ProviderID: 1, Subject: "s"})
		wantUnavailable(t, err)
	})

	t.Run("user_login_log", func(t *testing.T) {
		ul := NewUserLoginLog()
		_, _, err := ul.Paginate(ctx, dbquery.NewQuery(filter.UserLoginLog{}))
		wantUnavailable(t, err)
		err = ul.Create(ctx, &model.UserLoginLog{UserID: 1})
		wantUnavailable(t, err)
		err = ul.Save(ctx, &model.UserLoginLog{UserID: 1})
		wantUnavailable(t, err)
		_, err = ul.First(ctx, 1)
		wantUnavailable(t, err)
		_, err = ul.FirstByUser(ctx, 1)
		wantUnavailable(t, err)
	})

	t.Run("user", func(t *testing.T) {
		u := NewUser()
		err := u.Create(ctx, []int8{1}, &model.User{}, &model.UserStat{})
		wantUnavailable(t, err)
		err = u.Update(ctx, 1, UserChanges{}, []int8{1})
		wantUnavailable(t, err)
		err = u.CreateAndBindThirdUser(ctx, []int8{1}, &model.User{}, &model.UserStat{FromPlatformID: attr.UserFromPlatformAccount}, 0)
		wantUnavailable(t, err)
		err = u.UpdateLoginAudit(ctx, 1, time.Now(), "127.0.0.1")
		wantUnavailable(t, err)
		err = u.UpdatePassword(ctx, 1, "p")
		wantUnavailable(t, err)
		err = u.SoftDelete(ctx, 1)
		wantUnavailable(t, err)
		_, err = u.AccountExistsUnscoped(ctx, "a")
		wantUnavailable(t, err)
		_, err = u.UpdateEmailIfBlank(ctx, 1, "a@b.c")
		wantUnavailable(t, err)
		err = u.SoftDeleteCascadeOIDC(ctx, 1)
		wantUnavailable(t, err)
	})
}
