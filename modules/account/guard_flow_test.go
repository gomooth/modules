package account

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/jwt"
	"github.com/gomooth/pkg/http/middleware"
	"github.com/gomooth/utils/userutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/modules/account/adminapi"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/dao"
	"server-api/modules/account/internal/model"
	"server-api/modules/account/userapi"
)

// TestAdminGuardFlow 受保护路由走通 guard 链（组合单点化前后的行为不变线，
// 真实 HTTP 登录（冒烟缺口闭环）
// → 无 token 拒 → 带 token 全链。自建一次性管理员（user_roles 组合索引修复
// 后 RoleSuper 不再被单列唯一锁死），用后清理。
func TestAdminGuardFlow(t *testing.T) {
	ctx := context.Background()
	// fresh-clone sqlite 开箱形态 redis 未启用：JWT 有状态 store 不可用
	//（登录→带 token 受保护链路的核心行为无法测，组件未启用是生产语义），
	// 该形态 skip——组件启用环境跑真断言
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用（sqlite 开箱形态）——本用例需有状态会话 store")
	}
	require.NoError(t, migrate(ctx)) // 保证组合索引与遗留单列索引清理已应用

	loginAccount := "admin-guard-flow-test@t.com"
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

	pwdHash, err := userutil.Sum("guard-pass-123")
	require.NoError(t, err)
	require.NoError(t, dao.NewUser().Create(ctx,
		[]int8{int8(RoleSuper)},
		&model.User{
			Account:      loginAccount,
			Nickname:     "守卫链测试",
			Password:     pwdHash,
			State:        1,
			CheckedGenre: uint8(RoleSuper), // CurrentRole() 读 CheckedGenre（admin 登录校验 RoleSuper）
		},
		&model.UserStat{FromPlatformID: attr.UserFromPlatformAccount},
	))

	gin.SetMode(gin.TestMode)
	router := gin.New()
	// 面路由的前提：端口基础链的协议级中间件（RESTFul 解析依赖 HttpContext 注入的上下文）
	router.Use(middleware.HttpContext())
	adminapi.Register(router)
	srv := httptest.NewServer(router)
	defer srv.Close()

	// 真实登录（公开组：controller 绑参 → service → token 响应）
	resp, err := http.Post(srv.URL+"/admin/account/auth/tokens", "application/json",
		strings.NewReader(`{"account":"`+loginAccount+`","password":"guard-pass-123"}`))
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusCreated, resp.StatusCode, "登录应成功（RESTful POST → 201）")
	var login struct {
		AccessToken string `json:"accessToken"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&login))
	assert.NotEmpty(t, login.AccessToken, "应返回 accessToken")

	// 无 token → 被拒（guard 确实在守卫）
	resp1, err := http.Get(srv.URL + "/admin/account/users")
	assert.NoError(t, err)
	resp1.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, resp1.StatusCode, "无 token 应被 guard 拒绝")

	// 带 token → 200（RESTFul + JWT + RoleSuper + 有状态 store 全链走通）
	req, err := http.NewRequest("GET", srv.URL+"/admin/account/users", nil)
	assert.NoError(t, err)
	req.Header.Set(jwt.TokenHeaderKey, login.AccessToken)
	resp2, err := http.DefaultClient.Do(req)
	assert.NoError(t, err)
	defer resp2.Body.Close()
	assert.Equal(t, http.StatusOK, resp2.StatusCode, "带 token 的受保护路由应走通 guard 链")
}

// TestUserGuardFlow 用户端 guard 链对称用例：自建一次性 RoleUser 用户走真实
// HTTP 登录，再以登出（DELETE /user/auth/tokens，挂 UserGuard 的受保护组）
// 验证全链。
func TestUserGuardFlow(t *testing.T) {
	ctx := context.Background()
	// fresh-clone sqlite 开箱形态 redis 未启用：JWT 有状态 store 不可用
	//（登录→带 token 受保护链路的核心行为无法测，组件未启用是生产语义），
	// 该形态 skip——组件启用环境跑真断言
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用（sqlite 开箱形态）——本用例需有状态会话 store")
	}
	loginAccount := "user-guard-flow-test@t.com"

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

	pwdHash, err := userutil.Sum("user-pass-123")
	require.NoError(t, err)
	require.NoError(t, dao.NewUser().Create(ctx,
		[]int8{int8(RoleUser)},
		&model.User{
			Account:      loginAccount,
			Nickname:     "用户守卫链测试",
			Password:     pwdHash,
			State:        1,
			CheckedGenre: uint8(RoleUser),
		},
		&model.UserStat{FromPlatformID: attr.UserFromPlatformAccount},
	))

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(middleware.HttpContext())
	userapi.Register(router)
	srv := httptest.NewServer(router)
	defer srv.Close()

	// 真实登录（公开组）
	resp, err := http.Post(srv.URL+"/user/account/auth/tokens", "application/json",
		strings.NewReader(`{"account":"`+loginAccount+`","password":"user-pass-123"}`))
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusCreated, resp.StatusCode, "登录应成功（RESTful POST → 201）")
	var login struct {
		AccessToken string `json:"accessToken"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&login))
	assert.NotEmpty(t, login.AccessToken, "应返回 accessToken")

	// 无 token 登出 → 被拒（UserGuard 在守卫）
	req1, err := http.NewRequest("DELETE", srv.URL+"/user/account/auth/tokens", nil)
	require.NoError(t, err)
	resp1, err := http.DefaultClient.Do(req1)
	assert.NoError(t, err)
	resp1.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, resp1.StatusCode, "无 token 应被 UserGuard 拒绝")

	// 带 token 登出 → 200（RESTFul + JWT + RoleUser + 单端 store 全链走通）
	req2, err := http.NewRequest("DELETE", srv.URL+"/user/account/auth/tokens", nil)
	require.NoError(t, err)
	req2.Header.Set(jwt.TokenHeaderKey, login.AccessToken)
	resp2, err := http.DefaultClient.Do(req2)
	assert.NoError(t, err)
	defer resp2.Body.Close()
	assert.Equal(t, http.StatusNoContent, resp2.StatusCode, "带 token 的登出应走通 UserGuard 链（RESTful DELETE → 204）")
}
