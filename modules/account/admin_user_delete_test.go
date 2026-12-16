package account

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"testing"

	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/modules/account/internal/dao"
)

// TestAdminDeleteUser 管理端软删端点全链：未登录 401（guard 在守卫）；超管
// 登录态 DELETE /admin/account/users/:id → 204 空体且目标软删（默认 scope 读不
// 到、含软删行仍占用账号）；重复删除（目标已不存在）400；非法 id 400；超管
// 自删被拦（guard 链尾注入请求 ctx 的操作者身份生效——缺身份会是 10001、
// 放行则管理员被删）。
func TestAdminDeleteUser(t *testing.T) {
	flushLoginRateLimitKeys(t)
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用——本用例需有状态会话 store")
	}
	adminAccount := "flow-admin@t.com"
	createGuardFlowUser(t, adminAccount, "flow-pass-123", "流程管理员", int8(RoleSuper))
	srv := adminFlowServer(t)
	token := adminFlowLogin(t, srv, adminAccount, "flow-pass-123")

	target := "api-del-1"
	removeUserByAccount(t, target)
	t.Cleanup(func() { removeUserByAccount(t, target) })
	id := adminFlowCreate(t, srv, token, target, `[0]`)
	path := "/admin/account/users/" + strconv.FormatUint(uint64(id), 10)

	// 未登录 → 401（guard 在守卫）
	resp := flowSend(t, srv, http.MethodDelete, "", path, "")
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "无 token 应被 guard 拒绝")

	// 超管登录态删除 → 204 空体
	resp = flowSend(t, srv, http.MethodDelete, token, path, "")
	assert.Equal(t, http.StatusNoContent, resp.StatusCode, "删除用户应 204")
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Empty(t, raw, "204 响应体应为空")

	// 目标已软删：默认 scope 读不到、含软删行仍占用账号
	_, err = dao.NewVWUser().First(context.Background(), id)
	assert.True(t, xerror.IsXCode(err, xcode.DBRecordNotFound), "目标应已软删，实际: %v", err)
	exists, err := dao.NewUser().AccountExistsUnscoped(context.Background(), target)
	require.NoError(t, err)
	assert.True(t, exists, "软删行仍占用账号")

	// 重复删除（目标已不存在）→ 400，业务码为请求数据错误
	resp = flowSend(t, srv, http.MethodDelete, token, path, "")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "删除已不存在的用户应 400")
	assert.Equal(t, 10003, responseCode(t, resp), "目标不存在应落 ErrorRequestData")

	// 非法 id → 400
	resp = flowSend(t, srv, http.MethodDelete, token, "/admin/account/users/0", "")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "id 非法应 400")

	// 超管自删：操作者身份经 guard 链尾注入请求 ctx，先落超管保护 11017；
	// 操作者账号须仍在
	selfPath := "/admin/account/users/" + strconv.FormatUint(uint64(userIDByAccount(t, adminAccount)), 10)
	resp = flowSend(t, srv, http.MethodDelete, token, selfPath, "")
	assert.Equal(t, http.StatusForbidden, resp.StatusCode, "超管自删应 403")
	assert.Equal(t, 11017, responseCode(t, resp), "超管自删应落 11017（操作者身份经 guard 链尾注入）")
	userIDByAccount(t, adminAccount) // 被拒后操作者账号应仍存在（查不到即失败）
}

// responseCode 读错误响应体的业务码（读出即关闭响应体；非 JSON 即用例失败）。
func responseCode(t *testing.T, resp *http.Response) int {
	t.Helper()

	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	var failure struct {
		Code int `json:"code"`
	}
	require.NoError(t, json.Unmarshal(raw, &failure), "错误响应应为 JSON：%s", raw)
	return failure.Code
}
