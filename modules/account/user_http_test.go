package account

import (
	"io"
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
)

// 用户域管理端 HTTP 契约用例：真实登录走 guard 链全链（面路由 + AdminGuard）
// 验证 controller 层契约——守卫 401、路径参数闸、业务码透传与操作者身份贯通
//（controller 传 ctx.Request.Context()，guard 链尾写入请求 ctx 的操作者身份
// 流入 service，防自锁判定依赖它）。夹具复用包内 flow 形态。

// TestUserHTTPDeleteGuardAndParams DELETE /admin/account/users/:id 的守卫与
// 参数契约：无 Bearer 一律 401（AdminGuard 在守卫）；id<=0 折框架参数码
// RequestParamError（业务码 400）；合法 id 软删成功出 204 且列表不再可见。
func TestUserHTTPDeleteGuardAndParams(t *testing.T) {
	flushLoginRateLimitKeys(t)
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用——本用例需有状态会话 store")
	}

	// 先建管理员（角色档 super，本用例不删它）：删除对象的 id 恒在其后，不落
	// 主键 1 的保留账号位（该位删除恒 11017，与用例语义无关）
	adminAccount := "user-http-del-admin@t.com"
	createGuardFlowUser(t, adminAccount, "del-admin-123", "删除管理员", int8(RoleSuper))
	srv := adminFlowServer(t)
	token := adminFlowLogin(t, srv, adminAccount, "del-admin-123")

	// 删除对象经接口建号（先清历史、用例尾硬删）：删除成功会向共享 Redis 槽位
	// 写踢下线标记，行删除不覆盖它——清理须连带撤销标记（removeUserByAccount
	// 形态，先例 admin_user_delete_test）
	victimAccount := "user-http-del-victim@t.com"
	removeUserByAccount(t, victimAccount)
	t.Cleanup(func() { removeUserByAccount(t, victimAccount) })
	victimID := adminFlowCreate(t, srv, token, victimAccount, `[0]`)
	victimPath := "/admin/account/users/" + strconv.FormatUint(uint64(victimID), 10)

	// 无 Bearer：401（AdminGuard 拒绝，未到 controller）；响应体就地读尽关闭，
	// 不悬到用例尾清理
	resp := flowSend(t, srv, http.MethodDelete, "", victimPath, "")
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "无 Bearer 删除应被 guard 拒绝")
	_, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	// id<=0：controller 参数闸，框架参数码 RequestParamError（码 400，HTTP 400）
	resp = flowSend(t, srv, http.MethodDelete, token, "/admin/account/users/0", "")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "id<=0 应 400")
	assert.Equal(t, 400, responseCode(t, resp), "id<=0 应折框架参数码 RequestParamError(400)")

	// 合法删除：204（软删成功）；随后列表查不到该账号
	resp = flowSend(t, srv, http.MethodDelete, token, victimPath, "")
	assert.Equal(t, http.StatusNoContent, resp.StatusCode, "合法删除应 204")
	resp = flowSend(t, srv, http.MethodGet, token, "/admin/account/users?account="+victimAccount, "")
	require.Equal(t, http.StatusOK, resp.StatusCode, "列表应可达")
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), victimAccount, "软删后列表不应再出现该账号")
}

// TestUserHTTPEmailInvalidPassThrough 非法邮箱的业务码透传（HTTP 全链）：
// Validate 返回已携带业务码的 11015，controller 经 validateErr 出口原样透传
// （不被通用参数码折叠——前端按码提示的依据）；合法邮箱照常受理。
func TestUserHTTPEmailInvalidPassThrough(t *testing.T) {
	flushLoginRateLimitKeys(t)
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用——本用例需有状态会话 store")
	}

	adminAccount := "user-http-email-admin@t.com"
	createGuardFlowUser(t, adminAccount, "email-admin-123", "邮箱管理员", int8(RoleSuper))
	srv := adminFlowServer(t)
	token := adminFlowLogin(t, srv, adminAccount, "email-admin-123")

	// 经接口建号不经 createGuardFlowUser：对照账号先清历史、用例尾硬删
	//——-count=2 复跑第二迭代不撞账号唯一约束
	const (
		emailBadAccount = "user-http-email-v@t.com"
		emailOKAccount  = "user-http-email-ok@t.com"
	)
	removeUserByAccount(t, emailBadAccount)
	removeUserByAccount(t, emailOKAccount)
	t.Cleanup(func() {
		removeUserByAccount(t, emailBadAccount)
		removeUserByAccount(t, emailOKAccount)
	})

	// 非法邮箱：400 且业务码 11015 原样透传
	resp := adminFlowPost(t, srv, token, "/admin/account/users",
		`{"account":"`+emailBadAccount+`","nickname":"n","password":"pass-123456","email":"not-an-email","genres":[0]}`)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "非法邮箱应 400")
	assert.Equal(t, 11015, responseCode(t, resp), "业务码 11015 应原样透传（不得折叠成通用参数码）")

	// 合法邮箱照常受理（对照）
	resp = adminFlowPost(t, srv, token, "/admin/account/users",
		`{"account":"`+emailOKAccount+`","nickname":"n","password":"pass-123456","email":"ok@example.test","genres":[0]}`)
	assert.Equal(t, http.StatusCreated, resp.StatusCode, "合法邮箱应创建成功")
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"email":"ok@example.test"`, "响应实体应带邮箱")
}

// TestUserHTTPSelfDisableActorPropagation 操作者身份贯通（HTTP 层契约）：
// controller 传给 service 的是 ctx.Request.Context()，guard 链尾写入请求 ctx
// 的操作者身份随之流入——登录者禁用自己被 11016 拦下（controller 若绕过请求
// ctx 直传 gin 上下文，操作者判定拿不到登录者身份，防自锁即失准）。
func TestUserHTTPSelfDisableActorPropagation(t *testing.T) {
	flushLoginRateLimitKeys(t)
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用——本用例需有状态会话 store")
	}

	selfAccount := "user-http-self@t.com"
	createGuardFlowUser(t, selfAccount, "self-pass-123", "自禁用户", int8(RoleSuper))
	srv := adminFlowServer(t)
	token := adminFlowLogin(t, srv, selfAccount, "self-pass-123")
	selfID := userIDByAccount(t, selfAccount)

	body := `{"account":"` + selfAccount + `","nickname":"自禁用户","state":0,"genres":[1]}`
	resp := adminFlowPut(t, srv, token,
		"/admin/account/users/"+strconv.FormatUint(uint64(selfID), 10), body)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "禁用自己应 400")
	assert.Equal(t, 11016, responseCode(t, resp), "防自锁应识别操作者并拒绝（操作者身份经请求 ctx 贯通）")
}
