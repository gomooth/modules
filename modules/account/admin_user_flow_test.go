package account

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/jwt"
	"github.com/gomooth/pkg/http/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/modules/account/adminapi"
	"server-api/modules/account/internal/dao"
	"server-api/modules/account/internal/helper"
	"server-api/modules/account/userapi"
)

// flowServer 只挂一个面的路由作为测试服务（随用例结束关闭）。
func flowServer(t *testing.T, register func(*gin.Engine)) *httptest.Server {
	t.Helper()

	gin.SetMode(gin.TestMode)
	router := gin.New()
	// 面路由的前提：端口基础链的协议级中间件（RESTFul 解析依赖 HttpContext 注入的上下文）
	router.Use(middleware.HttpContext())
	register(router)
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)
	return srv
}

// adminFlowServer 只挂管理端面的测试服务。
func adminFlowServer(t *testing.T) *httptest.Server {
	t.Helper()
	return flowServer(t, adminapi.Register)
}

// userFlowServer 只挂用户端面的测试服务。
func userFlowServer(t *testing.T) *httptest.Server {
	t.Helper()
	return flowServer(t, userapi.Register)
}

// adminFlowLogin 管理端真实登录，返回 accessToken（登录失败即终止用例，失败
// 信息带响应体便于排障）。
func adminFlowLogin(t *testing.T, srv *httptest.Server, account, password string) string {
	t.Helper()

	body, err := json.Marshal(map[string]string{"account": account, "password": password})
	require.NoError(t, err)
	resp := adminFlowPost(t, srv, "", "/admin/account/auth/tokens", string(body))
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, resp.StatusCode, "登录应成功（RESTful POST → 201），响应：%s", raw)
	var login struct {
		AccessToken string `json:"accessToken"`
	}
	require.NoError(t, json.Unmarshal(raw, &login), "登录响应应为 JSON")
	require.NotEmpty(t, login.AccessToken, "应返回 accessToken")
	return login.AccessToken
}

// flowSend 发 JSON 请求，token 非空时带 Authorization 头；响应体随用例结束关闭。
func flowSend(t *testing.T, srv *httptest.Server, method, token, path, body string) *http.Response {
	t.Helper()

	req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set(jwt.AuthorizationHeaderKey, jwt.AuthorizationValue(token))
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// adminFlowPost 发管理端 JSON POST。
func adminFlowPost(t *testing.T, srv *httptest.Server, token, path, body string) *http.Response {
	t.Helper()
	return flowSend(t, srv, http.MethodPost, token, path, body)
}

// adminFlowPut 发管理端 JSON PUT。
func adminFlowPut(t *testing.T, srv *httptest.Server, token, path, body string) *http.Response {
	t.Helper()
	return flowSend(t, srv, http.MethodPut, token, path, body)
}

// userFlowLogin 用户端真实登录（POST /user/account/auth/tokens），不断言状态码，
// 响应交用例裁决。
func userFlowLogin(t *testing.T, srv *httptest.Server, account, password string) *http.Response {
	t.Helper()

	body, err := json.Marshal(map[string]string{"account": account, "password": password})
	require.NoError(t, err)
	return flowSend(t, srv, http.MethodPost, "", "/user/account/auth/tokens", string(body))
}

// adminFlowCreate 经管理端接口建用户（密码 123456、昵称 n），返回新用户 ID。
func adminFlowCreate(t *testing.T, srv *httptest.Server, token, account, genres string) uint {
	t.Helper()

	resp := adminFlowPost(t, srv, token, "/admin/account/users",
		`{"account":"`+account+`","password":"123456","nickname":"n","genres":`+genres+`}`)
	require.Equal(t, http.StatusCreated, resp.StatusCode, "建用户应 201")
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	var created struct {
		ID uint `json:"id"`
	}
	require.NoError(t, json.Unmarshal(raw, &created), "建用户响应应为 JSON：%s", raw)
	require.NotZero(t, created.ID, "建用户响应应带用户 ID")
	return created.ID
}

// removeUserByAccount 按账号硬删测试用户及其角色、统计行，并撤销踢下线
// 封禁标记：管理端修改接口的禁用/降权触发会经全局会话客户端向共享 Redis
// 槽位写短期标记（TTL 覆盖 access 残余窗口），行删除不覆盖它——派生库自增
// ID 每个测试进程都从小号起，残留标记会误伤后续进程同号新用户（守卫链 401）。
// 清理失败即用例失败。
func removeUserByAccount(t *testing.T, account string) {
	t.Helper()
	db, _ := global.Database().Get("platform")
	var id uint
	_ = db.Raw("SELECT id FROM users WHERE account = ?", account).Scan(&id).Error
	require.NoError(t, dao.RemoveUserByAccountForTest(account))
	if id != 0 {
		helper.UnblockAdminUser(context.Background(), id)
	}
}

// TestAdminCreateRejectsUnknownGenre 非法角色值经管理端建用户接口被拒绝：
// 400 且拒绝原因是角色值域校验。同账号残留时校验一旦失效，接口以
// 「数据已存在」同样回 400——只断言状态码分不清拒绝原因，账号先清理，
// 并断言响应体文案。
func TestAdminCreateRejectsUnknownGenre(t *testing.T) {
	flushLoginRateLimitKeys(t)
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用——本用例需有状态会话 store")
	}
	createGuardFlowUser(t, "flow-admin@t.com", "flow-pass-123", "流程管理员", int8(RoleSuper))
	srv := adminFlowServer(t)
	token := adminFlowLogin(t, srv, "flow-admin@t.com", "flow-pass-123")
	removeUserByAccount(t, "api-unknown-genre")
	t.Cleanup(func() { removeUserByAccount(t, "api-unknown-genre") })

	resp := adminFlowPost(t, srv, token, "/admin/account/users",
		`{"account":"api-unknown-genre","password":"123456","nickname":"n","genres":[5]}`)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "非法角色值应 400")
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	var failure struct {
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(raw, &failure), "错误响应应为 JSON：%s", raw)
	assert.Contains(t, failure.Message, "角色值不合法", "拒绝原因应是角色值域校验，响应：%s", raw)
}

// TestAdminCreateRejectsScriptAvatar 脚本协议的头像地址经管理端建用户接口
// 被拒绝：400 且拒绝原因是头像地址校验。同账号残留时「数据已存在」同样
// 400，只断言状态码分不清拒绝原因——账号先清理，并断言响应体文案。
func TestAdminCreateRejectsScriptAvatar(t *testing.T) {
	flushLoginRateLimitKeys(t)
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用——本用例需有状态会话 store")
	}
	createGuardFlowUser(t, "flow-admin@t.com", "flow-pass-123", "流程管理员", int8(RoleSuper))
	srv := adminFlowServer(t)
	token := adminFlowLogin(t, srv, "flow-admin@t.com", "flow-pass-123")
	removeUserByAccount(t, "api-script-avatar")
	t.Cleanup(func() { removeUserByAccount(t, "api-script-avatar") })

	resp := adminFlowPost(t, srv, token, "/admin/account/users",
		`{"account":"api-script-avatar","password":"123456","nickname":"n","avatarUrl":"javascript:alert(1)","genres":[0]}`)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "脚本协议的头像地址应 400")
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	var failure struct {
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(raw, &failure), "错误响应应为 JSON：%s", raw)
	assert.Contains(t, failure.Message, "头像地址不合法", "拒绝原因应是头像地址校验，响应：%s", raw)
}

// TestAdminCreateSuperThenLogin 经管理端接口创建的超管能登录管理端。
func TestAdminCreateSuperThenLogin(t *testing.T) {
	flushLoginRateLimitKeys(t)
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用——本用例需有状态会话 store")
	}
	createGuardFlowUser(t, "flow-admin@t.com", "flow-pass-123", "流程管理员", int8(RoleSuper))
	srv := adminFlowServer(t)
	token := adminFlowLogin(t, srv, "flow-admin@t.com", "flow-pass-123")
	t.Cleanup(func() { removeUserByAccount(t, "api-super-1") })

	resp := adminFlowPost(t, srv, token, "/admin/account/users",
		`{"account":"api-super-1","password":"123456","nickname":"n","genres":[1]}`)
	require.Equal(t, http.StatusCreated, resp.StatusCode, "建超管应 201")

	resp = adminFlowPost(t, srv, "", "/admin/account/auth/tokens",
		`{"account":"api-super-1","password":"123456"}`)
	assert.Equal(t, http.StatusCreated, resp.StatusCode, "接口建出的超管应能登录管理端")
}

// TestAdminCreateCheckedGenreIsMaxGenre 经管理端接口建用户时，当前选择角色取提交角色中的最大值（响应回显库内真实值）。
func TestAdminCreateCheckedGenreIsMaxGenre(t *testing.T) {
	flushLoginRateLimitKeys(t)
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用——本用例需有状态会话 store")
	}
	createGuardFlowUser(t, "flow-admin@t.com", "flow-pass-123", "流程管理员", int8(RoleSuper))
	srv := adminFlowServer(t)
	token := adminFlowLogin(t, srv, "flow-admin@t.com", "flow-pass-123")

	for _, tc := range []struct {
		name     string
		account  string
		genres   string
		expected uint8
	}{
		{"仅超管", "api-genre-super", `[1]`, uint8(RoleSuper)},
		{"超管与普通用户并存取超管", "api-genre-mixed", `[0,1]`, uint8(RoleSuper)},
		{"仅普通用户保持零值", "api-genre-user", `[0]`, uint8(RoleUser)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			removeUserByAccount(t, tc.account)
			t.Cleanup(func() { removeUserByAccount(t, tc.account) })

			resp := adminFlowPost(t, srv, token, "/admin/account/users",
				`{"account":"`+tc.account+`","password":"123456","nickname":"n","genres":`+tc.genres+`}`)
			require.Equal(t, http.StatusCreated, resp.StatusCode, "建用户应 201")

			raw, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			var created struct {
				CheckedGenre uint8 `json:"checkedGenre"`
			}
			require.NoError(t, json.Unmarshal(raw, &created), "建用户响应应为 JSON：%s", raw)
			assert.Equal(t, tc.expected, created.CheckedGenre, "当前选择角色应取提交角色中的最大值")
		})
	}
}

// TestUserLoginAllowedForPlainUser 经接口建的普通用户能登录用户端。
func TestUserLoginAllowedForPlainUser(t *testing.T) {
	flushLoginRateLimitKeys(t)
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用——本用例需有状态会话 store")
	}
	createGuardFlowUser(t, "flow-admin@t.com", "flow-pass-123", "流程管理员", int8(RoleSuper))
	srv := adminFlowServer(t)
	token := adminFlowLogin(t, srv, "flow-admin@t.com", "flow-pass-123")
	t.Cleanup(func() { removeUserByAccount(t, "api-user-1") })
	adminFlowCreate(t, srv, token, "api-user-1", `[0]`)

	resp := userFlowLogin(t, userFlowServer(t), "api-user-1", "123456")
	assert.Equal(t, http.StatusCreated, resp.StatusCode, "普通用户应能登录用户端")
}

// TestUserLoginRejectedForApiCreatedSuper 经接口建的超管不登用户端（登录资格以用户持有的角色行为准）。
func TestUserLoginRejectedForApiCreatedSuper(t *testing.T) {
	flushLoginRateLimitKeys(t)
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用——本用例需有状态会话 store")
	}
	createGuardFlowUser(t, "flow-admin@t.com", "flow-pass-123", "流程管理员", int8(RoleSuper))
	srv := adminFlowServer(t)
	token := adminFlowLogin(t, srv, "flow-admin@t.com", "flow-pass-123")
	t.Cleanup(func() { removeUserByAccount(t, "api-super-2") })
	adminFlowCreate(t, srv, token, "api-super-2", `[1]`)

	resp := userFlowLogin(t, userFlowServer(t), "api-super-2", "123456")
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "超管不应登进用户端")
}

// TestUserLoginAllowedAfterSuperRemoved 超管角色被移除后恢复可登用户端。
func TestUserLoginAllowedAfterSuperRemoved(t *testing.T) {
	flushLoginRateLimitKeys(t)
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用——本用例需有状态会话 store")
	}
	createGuardFlowUser(t, "flow-admin@t.com", "flow-pass-123", "流程管理员", int8(RoleSuper))
	srv := adminFlowServer(t)
	token := adminFlowLogin(t, srv, "flow-admin@t.com", "flow-pass-123")
	t.Cleanup(func() { removeUserByAccount(t, "api-super-3") })
	id := adminFlowCreate(t, srv, token, "api-super-3", `[1]`)

	// 经管理端修改接口把角色改成普通用户
	resp := adminFlowPut(t, srv, token, "/admin/account/users/"+strconv.FormatUint(uint64(id), 10),
		`{"account":"api-super-3","nickname":"n","genres":[0],"state":1}`)
	require.Equal(t, http.StatusCreated, resp.StatusCode, "经管理端改用户应成功")

	resp = userFlowLogin(t, userFlowServer(t), "api-super-3", "123456")
	assert.Equal(t, http.StatusCreated, resp.StatusCode, "超管角色被移除后应能登录用户端")
}
