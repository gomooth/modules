package adminapitest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/xerror/xcode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
)

// superRouter 守卫链种子 + super 用户路由（短路放行，直达控制器校验段）。
func superRouter(t *testing.T) *gin.Engine {
	t.Helper()
	seedGuard(t)
	return NewRouter(811)
}

// assertBizError 断言 HTTP 状态码与响应体业务码。（模块校验/值域类业务码映射
// 400、资源不存在类 404、守卫类 403；框架参数错误码为 400。）

func assertBizError(t *testing.T, code int, body string, wantHTTP, wantBizCode int) {
	t.Helper()
	require.Equal(t, wantHTTP, code, "http status, body: %s", body)
	var res ResBody
	require.NoError(t, json.Unmarshal([]byte(body), &res), "body: %s", body)
	assert.Equal(t, wantBizCode, res.Code, "业务码不符，body: %s", body)
}

// TestHTTPMenuTypeInvalid 菜单创建类型值域校验（原服务层用例迁 HTTP 层）：
// 非法类型拒绝并返回业务码。
func TestHTTPMenuTypeInvalid(t *testing.T) {
	r := superRouter(t)

	code, body := Do(r, http.MethodPost, "/admin/rbac/menus", map[string]any{
		"parentId": 0, "title": "httptest-menu", "type": 99, "state": 1,
	})
	assertBizError(t, code, body, http.StatusBadRequest, ecode.MenuTypeInvalid.Code())
}

// TestHTTPPermissionDetailIDNonPositive 权限点详情 id 非正数返回 400 参数错误
// （原控制器层用例迁 HTTP 层）。
func TestHTTPPermissionDetailIDNonPositive(t *testing.T) {
	r := superRouter(t)

	code, body := Do(r, http.MethodGet, "/admin/rbac/permissions/0", nil)
	assertBizError(t, code, body, http.StatusBadRequest, xcode.RequestParamError.Code())
}

// TestHTTPPermissionListTypeFilterInvalid 权限点列表 type 过滤非法值返回
// 业务码（原服务层用例迁 HTTP 层）。
func TestHTTPPermissionListTypeFilterInvalid(t *testing.T) {
	r := superRouter(t)

	code, body := Do(r, http.MethodGet, "/admin/rbac/permissions?type=99", nil)
	assertBizError(t, code, body, http.StatusBadRequest, ecode.PermissionTypeInvalid.Code())
}

// TestHTTPReplaceUserRolesNonPositiveRoleID 用户换绑角色请求校验：角色 id
// 必须为正（原请求校验用例迁 HTTP 层）。
func TestHTTPReplaceUserRolesNonPositiveRoleID(t *testing.T) {
	r := superRouter(t)

	code, body := Do(r, http.MethodPut, "/admin/rbac/roles/users/812", map[string]any{
		"roleIds": []uint{1, 0},
	})
	assertBizError(t, code, body, http.StatusBadRequest, xcode.RequestParamError.Code())
}

// TestHTTPReplaceUserDepartmentsMultiPrimary 用户换绑部门请求校验：主部门
// 至多一条（原请求校验用例迁 HTTP 层）。
func TestHTTPReplaceUserDepartmentsMultiPrimary(t *testing.T) {
	r := superRouter(t)

	code, body := Do(r, http.MethodPut, "/admin/rbac/departments/users/812", map[string]any{
		"departments": []map[string]any{
			{"departmentId": 1, "isPrimary": true},
			{"departmentId": 2, "isPrimary": true},
		},
	})
	assertBizError(t, code, body, http.StatusBadRequest, ecode.DeptPrimaryInvalid.Code())
}

// TestHTTPDeleteDeptWithDisabledChild 部门删除防御：仅存停用子部门同样
// 拒绝（原服务层用例迁 HTTP 层）。
func TestHTTPDeleteDeptWithDisabledChild(t *testing.T) {
	r := superRouter(t)
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Department{}))
	cleanup := func() {
		db.Exec("DELETE FROM departments WHERE title LIKE 'httptest-dept-%'")
	}
	cleanup()
	t.Cleanup(cleanup)

	parent := &model.Department{ParentID: 0, Title: "httptest-dept-父", Sort: 1, State: 1}
	require.NoError(t, dao.NewDepartment().Create(ctx, parent))
	child := &model.Department{ParentID: parent.ID, Title: "httptest-dept-停用子", Sort: 1, State: 0}
	require.NoError(t, dao.NewDepartment().Create(ctx, child))

	code, body := Do(r, http.MethodDelete, fmt.Sprintf("/admin/rbac/departments/%d", parent.ID), nil)
	assertBizError(t, code, body, http.StatusBadRequest, ecode.DeptHasChildren.Code())
}
