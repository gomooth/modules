package account

// 会话链分歧行为特征测试（归一重构前置护栏）：user/admin 两面 auth service
// 同构主体在归一前，先对四处分歧行为拍特征快照——改密吊销、多端并存、
// 软单端踢旧。归一后同集跑绿即行为等价判据。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/modules/account/adminapi"
	"server-api/modules/account/userapi"
)

// featureTestEnv 建面路由 + 便捷请求器（形态同 guard_flow_test.go）。
type featureTestEnv struct {
	srv *httptest.Server
}

func newFeatureTestEnv(register func(*gin.Engine)) *featureTestEnv {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(middleware.HttpContext())
	register(router)
	return &featureTestEnv{srv: httptest.NewServer(router)}
}

// postJSON 发 JSON POST，返回状态码与解码 body。
func (e *featureTestEnv) postJSON(t *testing.T, path, body string) (int, map[string]any) {
	t.Helper()
	resp, err := http.Post(e.srv.URL+path, "application/json", strings.NewReader(body))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	return resp.StatusCode, m
}

// login 拿双 token（stateless 缺省形态）。
func (e *featureTestEnv) login(t *testing.T, path, account, password string) (access, refresh string) {
	t.Helper()
	code, m := e.postJSON(t, path, `{"account":"`+account+`","password":"`+password+`"}`)
	require.Equal(t, http.StatusCreated, code)
	access, _ = m["accessToken"].(string)
	refresh, _ = m["refreshToken"].(string)
	require.NotEmpty(t, access)
	require.NotEmpty(t, refresh)
	return access, refresh
}

// putJSON 带 Authorization 的 PUT 请求。
func (e *featureTestEnv) putJSON(t *testing.T, path, token, body string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPut, e.srv.URL+path, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	return resp.StatusCode, m
}

// deleteJSON 带 Authorization 的 DELETE 请求。
func (e *featureTestEnv) deleteJSON(t *testing.T, path, token string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodDelete, e.srv.URL+path, nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	return resp.StatusCode
}

// TestChangePwdUserFaceInvalidatesSession 改密吊销链（user 面，现状零覆盖）：
// 改密成功 → 旧 refresh token 刷新被拒（防改密后凭残留 refresh 续命）。
func TestChangePwdUserFaceInvalidatesSession(t *testing.T) {
	flushLoginRateLimitKeys(t)
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用（sqlite 开箱形态）——本用例需 refresh store")
	}
	loginAccount := "user-changepwd-test@t.com"
	createGuardFlowUser(t, loginAccount, "old-pass-123", "用户改密测试", int8(RoleUser))

	env := newFeatureTestEnv(userapi.Register)
	t.Cleanup(func() { env.srv.Close() })

	access, refresh := env.login(t, "/user/account/auth/tokens", loginAccount, "old-pass-123")
	code, _ := env.putJSON(t, "/user/account/auth/passwords", access,
		`{"oldPassword":"old-pass-123","newPassword":"new-pass-456"}`)
	require.Equal(t, http.StatusOK, code, "改密应成功")

	code, _ = env.postJSON(t, "/user/account/auth/tokens/refresh", `{"refreshToken":"`+refresh+`"}`)
	assert.Equal(t, http.StatusUnauthorized, code, "改密后旧 refresh 不得续命")
}

// TestChangePwdAdminFaceInvalidatesSession 管理端同构：改密吊销 refresh 族。
func TestChangePwdAdminFaceInvalidatesSession(t *testing.T) {
	flushLoginRateLimitKeys(t)
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用（sqlite 开箱形态）——本用例需 refresh store")
	}
	loginAccount := "admin-changepwd-test@t.com"
	createGuardFlowUser(t, loginAccount, "old-pass-123", "管理改密测试", int8(RoleSuper))

	env := newFeatureTestEnv(adminapi.Register)
	t.Cleanup(func() { env.srv.Close() })

	access, refresh := env.login(t, "/admin/account/auth/tokens", loginAccount, "old-pass-123")
	code, _ := env.putJSON(t, "/admin/account/auth/passwords", access,
		`{"oldPassword":"old-pass-123","newPassword":"new-pass-456"}`)
	require.Equal(t, http.StatusOK, code, "改密应成功")

	code, _ = env.postJSON(t, "/admin/account/auth/tokens/refresh", `{"refreshToken":"`+refresh+`"}`)
	assert.Equal(t, http.StatusUnauthorized, code, "改密后旧 refresh 不得续命")
}

// TestAdminMultiRefreshTokensCoexist 管理端多地并存（MultiRedisStore 特征）：
// 两地登录各自 refresh token 均可独立轮换。两次登录隔 1.1s 防同秒签发
// 确定性碰撞（同串即同 token）。
func TestAdminMultiRefreshTokensCoexist(t *testing.T) {
	flushLoginRateLimitKeys(t)
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用（sqlite 开箱形态）——本用例需 refresh store")
	}
	loginAccount := "admin-multi-refresh-t@t.com"
	createGuardFlowUser(t, loginAccount, "multi-pass-123", "多端并存测试", int8(RoleSuper))

	env := newFeatureTestEnv(adminapi.Register)
	t.Cleanup(func() { env.srv.Close() })

	_, refreshA := env.login(t, "/admin/account/auth/tokens", loginAccount, "multi-pass-123")
	time.Sleep(1100 * time.Millisecond)
	_, refreshB := env.login(t, "/admin/account/auth/tokens", loginAccount, "multi-pass-123")

	code, renewed := env.postJSON(t, "/admin/account/auth/tokens/refresh", `{"refreshToken":"`+refreshA+`"}`)
	require.Equal(t, http.StatusCreated, code, "A 端 refresh 应可轮换（多地并存）")
	assert.NotEmpty(t, renewed["refreshToken"])

	code, renewed = env.postJSON(t, "/admin/account/auth/tokens/refresh", `{"refreshToken":"`+refreshB+`"}`)
	require.Equal(t, http.StatusCreated, code, "B 端 refresh 应可独立轮换（A 端轮换不误伤 B）")
	assert.NotEmpty(t, renewed["refreshToken"])
}

// TestUserSecondLoginKicksOldRefreshToken 用户端软单端特征（issueToken 开头
// Clean）：第二设备登录后第一设备 refresh token 被踢（401）。
func TestUserSecondLoginKicksOldRefreshToken(t *testing.T) {
	flushLoginRateLimitKeys(t)
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用（sqlite 开箱形态）——本用例需 refresh store")
	}
	loginAccount := "user-soft-single-t@t.com"
	createGuardFlowUser(t, loginAccount, "soft-pass-123", "软单端测试", int8(RoleUser))

	env := newFeatureTestEnv(userapi.Register)
	t.Cleanup(func() { env.srv.Close() })

	_, refreshA := env.login(t, "/user/account/auth/tokens", loginAccount, "soft-pass-123")
	time.Sleep(1100 * time.Millisecond) // 防同秒签发碰撞（A/B 同串）
	_, refreshB := env.login(t, "/user/account/auth/tokens", loginAccount, "soft-pass-123")

	code, _ := env.postJSON(t, "/user/account/auth/tokens/refresh", `{"refreshToken":"`+refreshB+`"}`)
	require.Equal(t, http.StatusCreated, code, "第二设备（当前端）refresh 应有效")

	code, _ = env.postJSON(t, "/user/account/auth/tokens/refresh", `{"refreshToken":"`+refreshA+`"}`)
	assert.Equal(t, http.StatusUnauthorized, code, "软单端：第一设备 refresh 应被第二设备登录踢掉")
}

// TestLogoutRevokesRefreshButKeepsIssuedAccess 无状态登出语义：登出只吊销
// refresh 凭证（旧 refresh 续命返回 401），已签发的 access 在到期前仍通过验签。
func TestLogoutRevokesRefreshButKeepsIssuedAccess(t *testing.T) {
	flushLoginRateLimitKeys(t)
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用（sqlite 开箱形态）——本用例需 refresh store")
	}
	loginAccount := "user-logout-access-t@t.com"
	createGuardFlowUser(t, loginAccount, "logout-pass-123", "登出语义测试", int8(RoleUser))

	env := newFeatureTestEnv(userapi.Register)
	t.Cleanup(func() { env.srv.Close() })

	access, refresh := env.login(t, "/user/account/auth/tokens", loginAccount, "logout-pass-123")

	require.Equal(t, http.StatusNoContent, env.deleteJSON(t, "/user/account/auth/tokens", access), "登出应 204")
	code, _ := env.postJSON(t, "/user/account/auth/tokens/refresh", `{"refreshToken":"`+refresh+`"}`)
	assert.Equal(t, http.StatusUnauthorized, code, "登出后旧 refresh 不得续命")
	assert.Equal(t, http.StatusNoContent, env.deleteJSON(t, "/user/account/auth/tokens", access), "已签发的 access 在到期前仍通过验签（登出不吊销存量 access）")
}
