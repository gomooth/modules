package roles

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/modules/account"
	"server-api/modules/rbac/internal/ecode"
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
