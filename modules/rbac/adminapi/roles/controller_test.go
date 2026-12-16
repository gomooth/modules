package roles

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/account"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
	svc "server-api/modules/rbac/internal/service/admin/roles"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// stubFacade 测试替身：只覆写 UserBriefs（其余方法不被本包用例触达）。
type stubFacade struct {
	account.IFacade
	briefs []account.UserBrief
}

func (s stubFacade) UserBriefs(_ context.Context, _ ...int64) ([]account.UserBrief, error) {
	return s.briefs, nil
}

// TestEnsureUserExists 换绑角色前的用户存在性校验：不存在拒绝并返回业务码，存在放行。
func TestEnsureUserExists(t *testing.T) {
	orig := account.Facade
	t.Cleanup(func() { account.Facade = orig })

	t.Run("用户不存在", func(t *testing.T) {
		account.Facade = stubFacade{}
		err := ensureUserExists(context.Background(), 999999)
		assert.Error(t, err, "不存在用户换绑应拒绝")
		assert.True(t, xerror.IsErrorCode(err, ecode.RbacUserNotFound.Code()), "应返回用户不存在业务码，got %v", err)
	})

	t.Run("用户存在", func(t *testing.T) {
		account.Facade = stubFacade{briefs: []account.UserBrief{{ID: 7}}}
		assert.NoError(t, ensureUserExists(context.Background(), 7))
	})
}

// TestReplaceUserRolesRequestValidate 换绑请求校验：角色 id 必须为正。
func TestReplaceUserRolesRequestValidate(t *testing.T) {
	in := &svc.ReplaceUserRolesRequest{RoleIDs: []uint{1, 0}}
	err := in.Validate()
	assert.Error(t, err, "含零值角色 id 应拒绝")
	assert.True(t, xerror.IsErrorCode(err, xcode.RequestParamError.Code()), "应返回请求参数错误，got %v", err)

	ok := &svc.ReplaceUserRolesRequest{RoleIDs: []uint{1, 2}}
	assert.NoError(t, ok.Validate())
	assert.NoError(t, (&svc.ReplaceUserRolesRequest{}).Validate(), "空列表=清空绑定，放行")
}

// TestReplaceUserRolesWithoutUserUnauthorized 无登录用户拒绝 401：操作者身份
// 取自请求上下文，缺失即拒、不进入授权判定。
func TestReplaceUserRolesWithoutUserUnauthorized(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "userID", Value: "812"}}
	c.Request = httptest.NewRequest(http.MethodPut, "/admin/rbac/roles/users/812",
		strings.NewReader(`{"roleIds":[1]}`))
	c.Request.Header.Set("Content-Type", "application/json")

	new(Controller).ReplaceUserRoles(c)

	assert.Equal(t, http.StatusUnauthorized, w.Code, "body: %s", w.Body.String())
	var res struct {
		Code int `json:"code"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
	assert.Equal(t, xcode.Unauthorized.Code(), res.Code)
}

// TestReplaceUserPermissionsRequestValidate 直授请求校验：权限点 id 必须为正。
func TestReplaceUserPermissionsRequestValidate(t *testing.T) {
	in := &svc.ReplaceUserPermissionsRequest{PermissionIDs: []uint{1, 0}}
	err := in.Validate()
	assert.Error(t, err, "含零值权限点 id 应拒绝")
	assert.True(t, xerror.IsErrorCode(err, xcode.RequestParamError.Code()), "应返回请求参数错误，got %v", err)

	ok := &svc.ReplaceUserPermissionsRequest{PermissionIDs: []uint{1, 2}}
	assert.NoError(t, ok.Validate())
	assert.NoError(t, (&svc.ReplaceUserPermissionsRequest{}).Validate(), "空列表=清空直授，放行")
}

// TestReplaceUserPermissionsWithoutUserUnauthorized 无登录用户拒绝 401：操作者
// 身份取自请求上下文，缺失即拒、不进入授权判定。
func TestReplaceUserPermissionsWithoutUserUnauthorized(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "userID", Value: "812"}}
	c.Request = httptest.NewRequest(http.MethodPut, "/admin/rbac/roles/users/812/permissions",
		strings.NewReader(`{"permissionIds":[1]}`))
	c.Request.Header.Set("Content-Type", "application/json")

	new(Controller).ReplaceUserPermissions(c)

	assert.Equal(t, http.StatusUnauthorized, w.Code, "body: %s", w.Body.String())
	var res struct {
		Code int `json:"code"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
	assert.Equal(t, xcode.Unauthorized.Code(), res.Code)
}

// setupBatchRoles 批量查询 HTTP 用例的自持表与种子（收窄清理，防跨包互踩）。
func setupBatchRoles(t *testing.T) {
	t.Helper()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.RbacUserRole{}))
	cleanup := func() {
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id IN (701, 702)")
		db.Exec("DELETE FROM roles WHERE title LIKE 'ctrl-batch-%'")
	}
	cleanup()
	t.Cleanup(cleanup)

	roleA := &model.Role{Title: "ctrl-batch-a", State: 1}
	roleB := &model.Role{Title: "ctrl-batch-b", State: 1}
	require.NoError(t, db.Create(roleA).Error)
	require.NoError(t, db.Create(roleB).Error)
	require.NoError(t, db.Create(&model.RbacUserRole{UserID: 702, RoleID: roleA.ID}).Error)
	require.NoError(t, db.Create(&model.RbacUserRole{UserID: 702, RoleID: roleB.ID}).Error)
	// 用户 701 无任何绑定
}

// batchRoleIDs 按查询串批量取用户角色（面路由形态）。
func batchRoleIDs(t *testing.T, query string) (int, []svc.UserRolesItem) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/admin/rbac/roles/users", new(Controller).BatchUserRoles)
	r.GET("/admin/rbac/roles/users/:userID", new(Controller).UserRoles)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin/rbac/roles/users?userIds="+url.QueryEscape(query), nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		return w.Code, nil
	}
	var items []svc.UserRolesItem
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &items), "body: %s", w.Body.String())
	return w.Code, items
}

// TestBatchUserRolesParamGuard 批量查询参数闸：空/含零值/含非数字/超上限
// 201 个均 400 请求参数错误。
func TestBatchUserRolesParamGuard(t *testing.T) {
	ids := make([]string, 0, 201)
	for i := 1; i <= 201; i++ {
		ids = append(ids, strconv.Itoa(i))
	}
	cases := []struct {
		name  string
		query string
	}{
		{"空", ""},
		{"含零值", "701,0,702"},
		{"含非数字", "701,abc"},
		{"超上限 201 个", strings.Join(ids, ",")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet,
				"/admin/rbac/roles/users?userIds="+url.QueryEscape(tc.query), nil)

			new(Controller).BatchUserRoles(c)

			assert.Equal(t, http.StatusBadRequest, w.Code, "body: %s", w.Body.String())
			var res struct {
				Code int `json:"code"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
			assert.Equal(t, xcode.RequestParamError.Code(), res.Code, "body: %s", w.Body.String())
		})
	}
}

// TestParseBatchUserIDsBoundary userIds 解析边界：恰好 200 个（上限内）放行且
// 去重保序；尾随逗号（"701,"）产生空段——空段不是正整数，按请求参数错误拒绝
// （已定决策：不做容错修剪，畸形输入显式拒绝而非静默忽略；连续逗号同理）；
// 段两侧空白容忍（"701 , 702" 放行）。
func TestParseBatchUserIDsBoundary(t *testing.T) {
	ids := make([]string, 0, maxBatchUserIDs)
	for i := 1; i <= maxBatchUserIDs; i++ {
		ids = append(ids, strconv.Itoa(i))
	}
	got, err := parseBatchUserIDs(strings.Join(ids, ","))
	require.NoError(t, err, "恰好 200 个应放行")
	require.Len(t, got, maxBatchUserIDs)
	assert.Equal(t, uint(1), got[0], "保序")
	assert.Equal(t, uint(maxBatchUserIDs), got[len(got)-1])

	for _, bad := range []string{"701,", "701,,702", ",701"} {
		_, err := parseBatchUserIDs(bad)
		assert.Error(t, err, "空段 %q 应拒绝", bad)
		assert.True(t, xerror.IsErrorCode(err, xcode.RequestParamError.Code()), "空段应返回请求参数错误，got %v", err)
	}

	got, err = parseBatchUserIDs(" 701 , 702 ,701")
	require.NoError(t, err, "段两侧空白容忍")
	assert.Equal(t, []uint{701, 702}, got, "去重保序")
}

// TestBatchUserRolesRouteHTTP 批量查询出口形态：入参乱序去重、条目按 userId
// 升序、无角色用户空角色条目（静态路由 users 与 :userID 段共存，静态优先）。
func TestBatchUserRolesRouteHTTP(t *testing.T) {
	setupBatchRoles(t)

	code, items := batchRoleIDs(t, "701,702,702")
	require.Equal(t, http.StatusOK, code)
	require.Len(t, items, 2, "重复 userId 去重后两用户两条目")
	assert.Equal(t, uint(701), items[0].UserID, "条目按 userId 升序")
	assert.Equal(t, uint(702), items[1].UserID)

	if assert.NotNil(t, items[0].Roles, "无角色用户应为空数组而非 null") {
		assert.Empty(t, items[0].Roles)
	}
	if assert.Len(t, items[1].Roles, 2) {
		assert.Equal(t, "ctrl-batch-a", items[1].Roles[0].Title, "同用户角色按 id 升序")
		assert.Equal(t, "ctrl-batch-b", items[1].Roles[1].Title)
	}
}
