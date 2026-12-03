package auth

import (
	"context"
	"log"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/utils/userutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/dao"
	"server-api/modules/account/internal/model"
	"server-api/testhelper"
)

// TestMain 手写形态（先例：含建表前置——RunMain 无 init 钩子）。进程
// 隔离派生库为空库，表存在假设不再成立——包级统一自建（helper 收敛
// 三处清单）。无数据库时跳过整包。
func TestMain(m *testing.M) {
	if err := testhelper.SetupTestWithDB(); err != nil {
		log.Printf("skip %s tests: setup failed: %v", "auth", err)
		os.Exit(0)
	}
	dao.SetupAccountTablesForTest()
	code := m.Run()
	testhelper.Cleanup()
	os.Exit(code)
}

// TestLoginSuccessAndWrongPassword 登录服务行为测试（service 层此前零测试）。
// 建用户 → 正确密码登录成功 → 错误密码返回认证错误。
func TestLoginSuccessAndWrongPassword(t *testing.T) {
	// fresh-clone sqlite 开箱形态 redis 未启用：登录成功路径需有状态
	// 会话 store（组件未启用是生产语义），该形态 skip
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用（sqlite 开箱形态）——本用例需有状态会话 store")
	}
	ctx := context.Background()
	accountName := "userauth-login-test@t.com"

	db, _ := global.Database().Get("platform")
	cleanup := func() {
		var ids []uint
		db.Unscoped().Model(&model.User{}).Where("account = ?", accountName).Pluck("id", &ids)
		if len(ids) > 0 {
			db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserRole{})
			db.Unscoped().Where("id IN ?", ids).Delete(&model.User{})
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	pwdHash, err := userutil.Sum("right-pass-123")
	require.NoError(t, err)

	record := &model.User{
		Account:  accountName,
		Nickname: "登录测试",
		Password: pwdHash,
		State:    1,
	}
	stat := &model.UserStat{FromPlatformID: attr.UserFromPlatformAccount}
	genres := []int8{int8(attr.RoleUser)}
	require.NoError(t, dao.NewUser().Create(ctx, genres, record, stat))

	svc := new(Service)

	// 登录服务依赖请求级 gin 上下文（解析 App 头构建 token 元数据）
	newGinCtx := func() *gin.Context {
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		gtx, _ := gin.CreateTestContext(w)
		gtx.Request = httptest.NewRequest("POST", "/user/account/auth/tokens", nil)
		gtx.Request.Header.Set("Accept-Language", "zh-CN")
		return gtx
	}

	// 正确密码 → 登录成功，返回 token 实体
	tok, err := svc.Login(newGinCtx(), &CreateTokenRequest{
		Account:  accountName,
		Password: "right-pass-123",
	})
	require.NoError(t, err)
	require.NotNil(t, tok)
	assert.NotEmpty(t, tok.AccessToken)

	// 错误密码 → 认证错误（ecode 10100 语义）
	_, err = svc.Login(newGinCtx(), &CreateTokenRequest{
		Account:  accountName,
		Password: "wrong-pass",
	})
	assert.Error(t, err, "错误密码应返回认证错误")
}
