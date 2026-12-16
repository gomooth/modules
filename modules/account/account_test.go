package account

import (
	"context"
	"testing"

	"github.com/gomooth/utils/userutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/dao"
	"server-api/modules/account/internal/model"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// TestDBPrecheck 验证模块数据库连接的启动期预检（连接配置错误应在
// 启动期报明确错误，而非潜伏到首个请求 nil panic）。
func TestDBPrecheck(t *testing.T) {
	saved := config.Current().Modules
	t.Cleanup(func() { config.Current().Modules = saved })

	// 连接名配置错 → 预检报错
	config.Current().Modules = map[string]config.ModuleConfig{
		"account": {DBConnect: "not-exist"},
	}
	assert.Error(t, dbPrecheck(), "错误连接名应启动期报错")

	// 正确连接名 → 预检通过
	config.Current().Modules = map[string]config.ModuleConfig{
		"account": {DBConnect: "platform"},
	}
	assert.NoError(t, dbPrecheck())
}

// TestUserBriefCarriesAccountAndEmail UserBrief 跨模块契约携带账号与邮箱：
// UserBriefs 返回的简要信息必须带上 account 与 email，消费方直读不再回查。
func TestUserBriefCarriesAccountAndEmail(t *testing.T) {
	ctx := context.Background()
	require.NoError(t, migrate(ctx))
	account := "brief_acc"
	require.NoError(t, dao.RemoveUserByAccountForTest(account))
	t.Cleanup(func() { require.NoError(t, dao.RemoveUserByAccountForTest(account)) })

	pwdHash, err := userutil.Sum("brief-pass-123")
	require.NoError(t, err)
	record := &model.User{
		Account:      account,
		Nickname:     "简要信息",
		Email:        "brief@x.com",
		Password:     pwdHash,
		State:        1,
		CheckedGenre: uint8(RoleUser),
	}
	require.NoError(t, dao.NewUser().Create(ctx, []int8{int8(RoleUser)}, record,
		&model.UserStat{FromPlatformID: attr.UserFromPlatformAccount}))

	briefs, err := Facade.UserBriefs(ctx, int64(record.ID))
	require.NoError(t, err)
	require.Len(t, briefs, 1)
	assert.Equal(t, "brief_acc", briefs[0].Account, "UserBrief 应携带账号")
	assert.Equal(t, "brief@x.com", briefs[0].Email, "UserBrief 应携带邮箱")
}
