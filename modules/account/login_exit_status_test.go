package account

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"
	"github.com/gomooth/pkg/http/restful"
	"github.com/gomooth/utils/userutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/dao"
	"server-api/modules/account/internal/model"
	"server-api/modules/account/userapi"
)

// TestLoginAuthErrorExitStatus 登录认证失败的 HTTP 出口语义（出口冒烟）：
// 错误密码 → service 返回 ecode.ErrorAuthParams
// （10100）→ restful 出口按 e.HttpStatus() 渲染 401，客户端语义错误不再
// 污染 5xx 监控。真实 HTTP 形态对照 guard_flow/login_rate_limit 先例
// （NewServer + HttpContext 前提链）。
func TestLoginAuthErrorExitStatus(t *testing.T) {
	flushLoginRateLimitKeys(t)
	ctx := context.Background()
	// fresh-clone sqlite 开箱形态 redis 未启用：JWT 有状态 store 不可用
	//（登录→带 token 受保护链路的核心行为无法测，组件未启用是生产语义），
	// 该形态 skip——组件启用环境跑真断言
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用（sqlite 开箱形态）——本用例需有状态会话 store")
	}
	require.NoError(t, migrate(ctx))

	loginAccount := "login-exit-status-test@t.com"
	db, _ := global.Database().Get("platform")
	cleanup := func() {
		var ids []uint
		db.Unscoped().Model(&model.User{}).Where("account = ?", loginAccount).Pluck("id", &ids)
		if len(ids) > 0 {
			db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserRole{})
			db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserStat{})
			db.Unscoped().Where("id IN ?", ids).Delete(&model.User{})
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	pwdHash, err := userutil.Sum("exit-right-pass-123")
	require.NoError(t, err)
	require.NoError(t, dao.NewUser().Create(ctx,
		[]int8{int8(RoleUser)},
		&model.User{
			Account:      loginAccount,
			Nickname:     "出口语义测试",
			Password:     pwdHash,
			State:        1,
			CheckedGenre: uint8(RoleUser),
		},
		&model.UserStat{FromPlatformID: attr.UserFromPlatformAccount},
	))

	gin.SetMode(gin.TestMode)
	router := gin.New()
	// 端口基础链前提（RESTFul 解析依赖 HttpContext 注入的上下文，guard_flow 同款）
	router.Use(middleware.HttpContext())
	userapi.Register(router)
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)

	// 正确密码先行回归（防桩误配：登录链路本身可用）
	resp, err := http.Post(srv.URL+"/user/account/auth/tokens", "application/json",
		strings.NewReader(`{"account":"`+loginAccount+`","password":"exit-right-pass-123"}`))
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusCreated, resp.StatusCode, "正确密码应登录成功（201）")

	// 错误密码 → 10100 认证错误 → 401 出口（修复前为 500）
	resp2, err := http.Post(srv.URL+"/user/account/auth/tokens", "application/json",
		strings.NewReader(`{"account":"`+loginAccount+`","password":"exit-wrong-pass"}`))
	require.NoError(t, err)
	defer func() { _ = resp2.Body.Close() }()
	assert.Equal(t, http.StatusUnauthorized, resp2.StatusCode,
		"认证失败（10100）应出口 401 而非 500")
	assert.Equal(t, "10100", resp2.Header.Get(restful.ErrorCodeHeaderKey),
		"应携带 10100 错误码头（锚定确为 ErrorAuthParams 路径）")
}
