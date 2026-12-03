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
	"server-api/internal/registry"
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

// TestAdminLoginGateInjection 管理端登录资格闸反转（注入位契约）：
// 未注入=出厂 genre 超管判定（行为与反转前逐字节等价）；登记后各闸是
// 登录资格的全部裁决、须全部通过（genre 不再参与）——RBAC 子管理员
// （genre=user）经 gate 放行的核心场景。拒绝错误码恒为 ErrorAuthParams
// （不泄漏原因）。
func TestAdminLoginGateInjection(t *testing.T) {
	ctx := context.Background()
	t.Cleanup(registry.ResetForTest)

	superAccount := "admgate-super@t.com"
	userAccount := "admgate-user@t.com"

	db, _ := global.Database().Get("platform")
	cleanup := func() {
		var ids []uint
		db.Unscoped().Model(&model.User{}).
			Where("account IN ?", []string{superAccount, userAccount}).Pluck("id", &ids)
		if len(ids) > 0 {
			db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserRole{})
			db.Unscoped().Where("id IN ?", ids).Delete(&model.User{})
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	pwdHash, err := userutil.Sum("right-pass-123")
	require.NoError(t, err)

	newUser := func(account string, genre attr.Role) {
		record := &model.User{
			Account:      account,
			Nickname:     "闸测试",
			Password:     pwdHash,
			State:        1,
			CheckedGenre: uint8(genre), // 展示用的当前选择角色（CurrentRole() 读它）；登录资格查角色行，不读它
		}
		stat := &model.UserStat{FromPlatformID: attr.UserFromPlatformAccount}
		require.NoError(t, dao.NewUser().Create(ctx, []int8{int8(genre)}, record, stat))
	}
	newUser(superAccount, attr.RoleSuper)
	newUser(userAccount, attr.RoleUser)

	svc := new(Service)
	newGinCtx := func() *gin.Context {
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		gtx, _ := gin.CreateTestContext(w)
		gtx.Request = httptest.NewRequest("POST", "/admin/account/auth/tokens", nil)
		gtx.Request.Header.Set("Accept-Language", "zh-CN")
		return gtx
	}
	login := func(account string) (*TokenEntity, error) {
		return svc.Login(newGinCtx(), &CreateTokenRequest{
			Account:  account,
			Password: "right-pass-123",
		})
	}

	t.Run("未注入+genre_user_拒绝_出厂等价基线", func(t *testing.T) {
		registry.ResetForTest()
		_, err := login(userAccount)
		assert.Error(t, err, "未注入时 genre=user 登录 admin 应被拒")
	})

	t.Run("未注入+genre_super_成功_现有语义回归", func(t *testing.T) {
		if !config.Current().Data.Redis.Enabled {
			t.Skip("redis 未启用（sqlite 开箱形态）——成功路径需有状态会话 store")
		}
		registry.ResetForTest()
		tok, err := login(superAccount)
		require.NoError(t, err)
		assert.NotEmpty(t, tok.AccessToken)
	})

	t.Run("注入gate放行+genre_user_成功_反转生效", func(t *testing.T) {
		if !config.Current().Data.Redis.Enabled {
			t.Skip("redis 未启用（sqlite 开箱形态）——成功路径需有状态会话 store")
		}
		registry.ResetForTest()
		registry.RegisterAdminLoginGate(func(c context.Context, userID uint) bool {
			return true
		})
		tok, err := login(userAccount)
		require.NoError(t, err, "注入放行后 genre=user 子管理员应可登录 admin")
		assert.NotEmpty(t, tok.AccessToken)
	})

	t.Run("注入gate拒绝+genre_super_拒绝_gate唯一裁决", func(t *testing.T) {
		registry.ResetForTest()
		registry.RegisterAdminLoginGate(func(c context.Context, userID uint) bool {
			return false
		})
		_, err := login(superAccount)
		assert.Error(t, err, "注入即接管：gate false 时 genre=super 也应被拒")
	})

	t.Run("两闸全部通过才放行", func(t *testing.T) {
		if !config.Current().Data.Redis.Enabled {
			t.Skip("redis 未启用（sqlite 开箱形态）——成功路径需有状态会话 store")
		}
		registry.ResetForTest()
		registry.RegisterAdminLoginGate(func(c context.Context, userID uint) bool {
			return true
		})
		registry.RegisterAdminLoginGate(func(c context.Context, userID uint) bool {
			return true
		})
		tok, err := login(userAccount)
		require.NoError(t, err, "两闸都放行时应可登录")
		assert.NotEmpty(t, tok.AccessToken)
	})

	t.Run("任一闸拒绝即拒", func(t *testing.T) {
		if !config.Current().Data.Redis.Enabled {
			t.Skip("redis 未启用（sqlite 开箱形态）——放行路径需有状态会话 store，无法与拒绝区分")
		}
		// 先拒后许：若后登记者覆盖先登记者，登录会被放行
		registry.ResetForTest()
		registry.RegisterAdminLoginGate(func(c context.Context, userID uint) bool {
			return false
		})
		registry.RegisterAdminLoginGate(func(c context.Context, userID uint) bool {
			return true
		})
		_, err := login(superAccount)
		assert.Error(t, err, "任一闸拒绝即拒绝登录（全部通过才放行）")
	})
}
