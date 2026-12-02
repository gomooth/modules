package account

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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
	"server-api/modules/account/internal/helper"
	"server-api/modules/account/internal/model"
	"server-api/modules/account/userapi"
)

// createGuardFlowUser 建一次性测试用户（角色/统计随建、三表用后清理；
// 迁移幂等先跑保证组合索引就位）。账号须 ≤32 字符（users.account 列长——
// 超长在 MySQL 截断存储会使清理失配）。
func createGuardFlowUser(t *testing.T, account, password, nickname string, role int8) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, migrate(ctx))
	db, _ := global.Database().Get("platform")
	cleanup := func() {
		var ids []uint
		db.Unscoped().Model(&model.User{}).Where("account = ?", account).Pluck("id", &ids)
		if len(ids) > 0 {
			db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserRole{})
			db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserStat{})
			db.Unscoped().Where("id IN ?", ids).Delete(&model.User{})
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	pwdHash, err := userutil.Sum(password)
	require.NoError(t, err)
	require.NoError(t, dao.NewUser().Create(ctx,
		[]int8{role},
		&model.User{
			Account:      account,
			Nickname:     nickname,
			Password:     pwdHash,
			State:        1,
			CheckedGenre: uint8(role),
		},
		&model.UserStat{FromPlatformID: attr.UserFromPlatformAccount},
	))
}

// TestAdminGuardFlow 受保护路由走通 guard 链（组合单点化前后的行为不变线，
// 真实 HTTP 登录（冒烟缺口闭环）
// → 无 token 拒 → 带 token 全链。自建一次性管理员（user_roles 组合索引修复
// 后 RoleSuper 不再被单列唯一锁死），用后清理。
func TestAdminGuardFlow(t *testing.T) {
	// fresh-clone sqlite 开箱形态 redis 未启用：JWT 会话 store 不可用
	//（登录→带 token 受保护链路的核心行为无法测，组件未启用是生产语义），
	// 该形态 skip——组件启用环境跑真断言
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用（sqlite 开箱形态）——本用例需有状态会话 store")
	}
	loginAccount := "admin-guard-flow-test@t.com"
	// CurrentRole() 读 CheckedGenre（admin 登录校验 RoleSuper）
	createGuardFlowUser(t, loginAccount, "guard-pass-123", "守卫链测试", int8(RoleSuper))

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

	// 带 token → 200（RESTFul + JWT + RoleSuper + 会话 store 全链走通）
	req, err := http.NewRequest("GET", srv.URL+"/admin/account/users", nil)
	assert.NoError(t, err)
	req.Header.Set(jwt.AuthorizationHeaderKey, jwt.AuthorizationValue(login.AccessToken))
	resp2, err := http.DefaultClient.Do(req)
	assert.NoError(t, err)
	defer resp2.Body.Close()
	assert.Equal(t, http.StatusOK, resp2.StatusCode, "带 token 的受保护路由应走通 guard 链")
}

// TestUserGuardFlow 用户端 guard 链对称用例：自建一次性 RoleUser 用户走真实
// HTTP 登录，再以登出（DELETE /user/auth/tokens，挂 UserGuard 的受保护组）
// 验证全链。
func TestUserGuardFlow(t *testing.T) {
	// fresh-clone sqlite 开箱形态 redis 未启用：JWT 会话 store 不可用
	//（登录→带 token 受保护链路的核心行为无法测，组件未启用是生产语义），
	// 该形态 skip——组件启用环境跑真断言
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用（sqlite 开箱形态）——本用例需有状态会话 store")
	}
	loginAccount := "user-guard-flow-test@t.com"
	createGuardFlowUser(t, loginAccount, "user-pass-123", "用户守卫链测试", int8(RoleUser))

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
	req2.Header.Set(jwt.AuthorizationHeaderKey, jwt.AuthorizationValue(login.AccessToken))
	resp2, err := http.DefaultClient.Do(req2)
	assert.NoError(t, err)
	defer resp2.Body.Close()
	assert.Equal(t, http.StatusNoContent, resp2.StatusCode, "带 token 的登出应走通 UserGuard 链（RESTful DELETE → 204）")
}

// TestSessionModeFlow 会话形态与刷新流（终审测试欠账清偿）：stateless（默认）
// 登录双 token → access 过 guard → 刷新一次性轮换 → 旧 refresh 重放 401；
// 复位缓存切 stateful：登录响应无 refreshToken 字段、access 过滑动 guard。
func TestSessionModeFlow(t *testing.T) {
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用（sqlite 开箱形态）——本用例需会话/refresh store")
	}
	loginAccount := "admin-session-mode-test@t.com"
	createGuardFlowUser(t, loginAccount, "session-pass-123", "会话形态测试", int8(RoleSuper))
	// 形态缓存复位 + 收尾恢复缺省
	helper.ResetSessionModeForTest()
	t.Cleanup(func() {
		config.Current().App.SessionMode = ""
		helper.ResetSessionModeForTest()
	})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(middleware.HttpContext())
	adminapi.Register(router)
	srv := httptest.NewServer(router)
	defer srv.Close()

	postJSON := func(path, body string) (int, map[string]any) {
		resp, err := http.Post(srv.URL+path, "application/json", strings.NewReader(body))
		require.NoError(t, err)
		defer resp.Body.Close()
		var m map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&m)
		return resp.StatusCode, m
	}

	// —— stateless（默认形态）：双 token + 刷新流 ——
	code, login := postJSON("/admin/account/auth/tokens",
		`{"account":"`+loginAccount+`","password":"session-pass-123"}`)
	require.Equal(t, http.StatusCreated, code)
	accessToken, _ := login["accessToken"].(string)
	refreshToken, _ := login["refreshToken"].(string)
	require.NotEmpty(t, accessToken)
	require.NotEmpty(t, refreshToken, "stateless 登录应返回 refreshToken")
	assert.Equal(t, float64(1800), login["expire"], "access 口径 30 分钟")
	assert.Equal(t, float64(604800), login["refreshExpire"], "refresh 口径 7 天")

	// access 过无状态 guard（无 token 拒、带 token 200）
	req, _ := http.NewRequest("GET", srv.URL+"/admin/account/users", nil)
	req.Header.Set(jwt.AuthorizationHeaderKey, jwt.AuthorizationValue(accessToken))
	respA, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	respA.Body.Close()
	assert.Equal(t, http.StatusOK, respA.StatusCode, "stateless access 应过 guard")

	// 刷新：一次性轮换（隔 1.1s 保证 iat 不同秒——同秒签发 JWT 确定性碰撞
	// 会使新旧 refresh 同串，轮换自消）
	time.Sleep(1100 * time.Millisecond)
	code, renewed := postJSON("/admin/account/auth/tokens/refresh",
		`{"refreshToken":"`+refreshToken+`"}`)
	require.Equal(t, http.StatusCreated, code, "合法 refresh 应换新双 token")
	assert.NotEmpty(t, renewed["refreshToken"], "轮换应返回新 refreshToken")

	// 旧 refresh 重放：401（族吊销）
	code, _ = postJSON("/admin/account/auth/tokens/refresh",
		`{"refreshToken":"`+refreshToken+`"}`)
	assert.Equal(t, http.StatusUnauthorized, code, "已轮换的 refresh 重放应被拒")

	// —— 切 stateful：缓存复位+重建路由（guard 形态在 Register 期定形，须重挂） ——
	config.Current().App.SessionMode = "stateful"
	helper.ResetSessionModeForTest()
	router2 := gin.New()
	router2.Use(middleware.HttpContext())
	adminapi.Register(router2)
	srv.Close()
	srv = httptest.NewServer(router2)
	code, loginS := postJSON("/admin/account/auth/tokens",
		`{"account":"`+loginAccount+`","password":"session-pass-123"}`)
	require.Equal(t, http.StatusCreated, code)
	_, hasRefresh := loginS["refreshToken"]
	assert.False(t, hasRefresh, "stateful 登录不应返回 refreshToken")
	assert.Equal(t, float64(604800), loginS["expire"], "stateful expire 为绝对上限口径")
	accessS, _ := loginS["accessToken"].(string)
	require.NotEmpty(t, accessS)

	req2, _ := http.NewRequest("GET", srv.URL+"/admin/account/users", nil)
	req2.Header.Set(jwt.AuthorizationHeaderKey, jwt.AuthorizationValue(accessS))
	respB, err := http.DefaultClient.Do(req2)
	require.NoError(t, err)
	respB.Body.Close()
	assert.Equal(t, http.StatusOK, respB.StatusCode, "stateful access 应过滑动 guard")
}

// TestRefreshBannedUserRejected 封禁用户的 refresh 必须被拒且族吊销（封禁用户
// 曾可经 refresh 无限续命缺陷的回归护栏）：登录 → 封禁 → 刷新 401 → refresh
// store 该用户族清空（键/成员存在性断言，不碰 TTL/score 域）。
func TestRefreshBannedUserRejected(t *testing.T) {
	ctx := context.Background()
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用（sqlite 开箱形态）——本用例需 refresh store")
	}
	loginAccount := "admin-refresh-banned-test@t.com"
	db, _ := global.Database().Get("platform")
	createGuardFlowUser(t, loginAccount, "banned-pass-123", "封禁刷新测试", int8(RoleSuper))

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(middleware.HttpContext())
	adminapi.Register(router)
	srv := httptest.NewServer(router)
	defer srv.Close()

	postJSON := func(path, body string) (int, map[string]any) {
		resp, err := http.Post(srv.URL+path, "application/json", strings.NewReader(body))
		require.NoError(t, err)
		defer resp.Body.Close()
		var m map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&m)
		return resp.StatusCode, m
	}

	code, login := postJSON("/admin/account/auth/tokens",
		`{"account":"`+loginAccount+`","password":"banned-pass-123"}`)
	require.Equal(t, http.StatusCreated, code)
	refreshToken, _ := login["refreshToken"].(string)
	require.NotEmpty(t, refreshToken, "登录应返回 refreshToken")

	var userID uint
	require.NoError(t, db.Model(&model.User{}).Where("account = ?", loginAccount).Pluck("id", &userID).Error)
	require.NotZero(t, userID)
	zKey := fmt.Sprintf("jwt:refresh:%d", userID)

	// 前置：登录后管理端 refresh store（多地 zset）应存有该用户族
	n, err := global.AdminSessionStoreClient.ZCard(ctx, zKey).Result()
	require.NoError(t, err)
	require.Positive(t, int(n), "登录后 refresh store 应存有该用户族（前置）")

	// 封禁
	require.NoError(t, db.Model(&model.User{}).Where("account = ?", loginAccount).Update("state", 0).Error)

	code, _ = postJSON("/admin/account/auth/tokens/refresh",
		`{"refreshToken":"`+refreshToken+`"}`)
	assert.Equal(t, http.StatusUnauthorized, code, "封禁用户不得经 refresh 续命")

	n, err = global.AdminSessionStoreClient.ZCard(ctx, zKey).Result()
	require.NoError(t, err)
	assert.Zero(t, int(n), "封禁拒绝应伴随族吊销（refresh store 清空）")
}

// TestRefreshCrossFaceRejected 跨面 refresh 在对端直接拒绝且不触发族吊销
// （防误伤对端）：user 面签发的 refresh 打 admin 面刷新端点 → 401 → user 面
// refresh store 该用户键仍存在（存在性断言）。
func TestRefreshCrossFaceRejected(t *testing.T) {
	ctx := context.Background()
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用（sqlite 开箱形态）——本用例需 refresh store")
	}
	loginAccount := "user-crossface-test@t.com"
	db, _ := global.Database().Get("platform")
	createGuardFlowUser(t, loginAccount, "crossface-pass-123", "跨面刷新测试", int8(RoleUser))

	gin.SetMode(gin.TestMode)
	userRouter := gin.New()
	userRouter.Use(middleware.HttpContext())
	userapi.Register(userRouter)
	userSrv := httptest.NewServer(userRouter)
	defer userSrv.Close()

	adminRouter := gin.New()
	adminRouter.Use(middleware.HttpContext())
	adminapi.Register(adminRouter)
	adminSrv := httptest.NewServer(adminRouter)
	defer adminSrv.Close()

	postJSON := func(srvURL, path, body string) (int, map[string]any) {
		resp, err := http.Post(srvURL+path, "application/json", strings.NewReader(body))
		require.NoError(t, err)
		defer resp.Body.Close()
		var m map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&m)
		return resp.StatusCode, m
	}

	// user 面登录拿 refresh token（face=user 标识随签发写入）
	code, login := postJSON(userSrv.URL, "/user/account/auth/tokens",
		`{"account":"`+loginAccount+`","password":"crossface-pass-123"}`)
	require.Equal(t, http.StatusCreated, code)
	refreshToken, _ := login["refreshToken"].(string)
	require.NotEmpty(t, refreshToken, "user 面登录应返回 refreshToken")

	var userID uint
	require.NoError(t, db.Model(&model.User{}).Where("account = ?", loginAccount).Pluck("id", &userID).Error)
	require.NotZero(t, userID)
	sKey := fmt.Sprintf("jwt:refresh:%d", userID)

	// 前置：登录后用户端 refresh store（单端 String 键）应存在
	exists, err := global.SessionStoreClient.Exists(ctx, sKey).Result()
	require.NoError(t, err)
	require.Equal(t, int64(1), exists, "登录后用户端 refresh 键应存在（前置）")

	// user 面的 refresh 打 admin 面刷新端点：401（face 不匹配直接拒绝）
	code, _ = postJSON(adminSrv.URL, "/admin/account/auth/tokens/refresh",
		`{"refreshToken":"`+refreshToken+`"}`)
	assert.Equal(t, http.StatusUnauthorized, code, "跨面 refresh 应被对端拒绝")

	// 对端拒绝不族吊销：user 面 refresh 键仍在（防误伤对端）
	exists, err = global.SessionStoreClient.Exists(ctx, sKey).Result()
	require.NoError(t, err)
	assert.Equal(t, int64(1), exists, "对端拒绝不得吊销原面 refresh 族（防误伤）")
}

// TestLogoutRevokesRefresh 登出应连带吊销 refresh（防登出后凭残留 refresh
// 续命）：登录双 token → 登出 → 旧 refresh 刷新 401 + store 键已清。
func TestLogoutRevokesRefresh(t *testing.T) {
	ctx := context.Background()
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用（sqlite 开箱形态）——本用例需 refresh store")
	}
	loginAccount := "admin-logout-refresh-t@t.com"
	db, _ := global.Database().Get("platform")
	createGuardFlowUser(t, loginAccount, "logout-refresh-123", "登出吊销测试", int8(RoleSuper))

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(middleware.HttpContext())
	adminapi.Register(router)
	srv := httptest.NewServer(router)
	defer srv.Close()

	postJSON := func(path, body string) (int, map[string]any) {
		resp, err := http.Post(srv.URL+path, "application/json", strings.NewReader(body))
		require.NoError(t, err)
		defer resp.Body.Close()
		var m map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&m)
		return resp.StatusCode, m
	}

	code, login := postJSON("/admin/account/auth/tokens",
		`{"account":"`+loginAccount+`","password":"logout-refresh-123"}`)
	require.Equal(t, http.StatusCreated, code)
	accessToken, _ := login["accessToken"].(string)
	refreshToken, _ := login["refreshToken"].(string)
	require.NotEmpty(t, refreshToken, "登录应返回 refreshToken")

	// 登出（带 access token 的受保护 DELETE）
	req, err := http.NewRequest("DELETE", srv.URL+"/admin/account/auth/tokens", nil)
	require.NoError(t, err)
	req.Header.Set(jwt.AuthorizationHeaderKey, jwt.AuthorizationValue(accessToken))
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusNoContent, resp.StatusCode, "登出应走通 guard 链")

	// 登出后的旧 refresh：401（残留续命防线）
	code, _ = postJSON("/admin/account/auth/tokens/refresh",
		`{"refreshToken":"`+refreshToken+`"}`)
	assert.Equal(t, http.StatusUnauthorized, code, "登出后旧 refresh 不得续命")

	// store 键已清（登出联动吊销）
	var userID uint
	require.NoError(t, db.Model(&model.User{}).Where("account = ?", loginAccount).Pluck("id", &userID).Error)
	require.NotZero(t, userID)
	exists, err := global.AdminSessionStoreClient.Exists(ctx, fmt.Sprintf("jwt:refresh:%d", userID)).Result()
	require.NoError(t, err)
	assert.Zero(t, exists, "登出应连带清 refresh store 键")
}
