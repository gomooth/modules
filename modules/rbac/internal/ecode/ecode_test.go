package ecode

import (
	"net/http"
	"testing"

	"github.com/gomooth/xerror/xcode"
	"github.com/stretchr/testify/assert"
)

func TestGrantBoundaryCodesAndStatus(t *testing.T) {
	cases := []struct {
		c            xcode.XCode
		code, status int
	}{
		{RolesNotFound, 101002, 404}, {PermissionsNotFound, 101003, 404},
		{RoleTitleInvalid, 101004, 400}, {RoleStateInvalid, 101005, 400},
		{RoleDataScopeInvalid, 101006, 400}, {RoleTitleExists, 101007, 400},
		{MenusNotFound, 101008, 404},
		{MenuTitleInvalid, 101009, 400}, {MenuStateInvalid, 101010, 400},
		{DeptNotFound, 101011, 404}, {DeptHasChildren, 101012, 400},
		{DeptScopeInvalid, 101013, 400}, {DeptTitleInvalid, 101014, 400},
		{DeptStateInvalid, 101015, 400}, {SyncOccupied, 101016, 409},
		{MenuTypeInvalid, 101017, 400}, {RbacUserNotFound, 101018, 404},
		{DeptPrimaryInvalid, 101019, 400}, {PermissionTypeInvalid, 101020, 400},
		{RoleSuperProtected, 101021, 403}, {SuperHolderProtected, 101022, 403},
		{RoleSelfSuperRevokeDenied, 101023, 400}, {RoleSuperPrivilegeRequired, 101024, 403},
		{AuthorizationExceedsActor, 101025, 403}, {RoleGrantExceedsActor, 101026, 403},
		{MenuParentCycle, 101027, 400}, {MenuHasChildren, 101028, 400},
		{MenuEntryPermissionRequired, 101029, 400}, {PermissionTitleInvalid, 101030, 400},
		{PermissionStateInvalid, 101031, 400}, {PermissionMenuLocked, 101032, 400},
	}
	for _, c := range cases {
		assert.Equal(t, c.code, c.c.Code())
		assert.Equal(t, c.status, c.c.HttpStatus())
	}
}

// TestResourceNotFoundCodesMapTo404 资源不存在类五码一码一状态：统一 404
// （与同一资源 GET 命中 DBRecordNotFound 的 404 同口径——引用了不存在的资源
// 属请求侧错误但不属值域校验）；校验/值域类保持 400，内部错误保持 500。
func TestResourceNotFoundCodesMapTo404(t *testing.T) {
	for _, c := range []xcode.XCode{RolesNotFound, PermissionsNotFound, MenusNotFound, DeptNotFound, RbacUserNotFound} {
		assert.Equal(t, http.StatusNotFound, c.HttpStatus(), "码 %d 应映射 404", c.Code())
	}
	for _, c := range []xcode.XCode{RoleTitleInvalid, MenuTypeInvalid, PermissionStateInvalid, DeptHasChildren} {
		assert.Equal(t, http.StatusBadRequest, c.HttpStatus(), "校验/值域类码 %d 保持 400", c.Code())
	}
	assert.Equal(t, http.StatusInternalServerError, RbacInternalError.HttpStatus(), "内部错误保持 500")
}
