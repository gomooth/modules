// Package ecode rbac 模块私有错误码（号段 101xxx）。
// 通用 3xxx/4xxx 见 shared/ecode；本模块码从 101001 起递增。
package ecode

import (
	"net/http"

	"github.com/gomooth/xerror/xcode"
)

// NOTE: 模块业务错误码（101xxx 段，文案登记进模块 langs/）
// 新码按数值升序在此之后递增（langs 键序守护同口径）。

var RbacInternalError = xcode.NewWithMessage(101001, "rbac 模块内部错误")

// 业务码统一按类映射 HTTP 状态（一码一状态）：校验/值域/子节点存在类 → 400
// （客户端输入错误不得计入 5xx）；资源不存在类 → 404（同一资源的 GET 已按
// DBRecordNotFound 返 404，引用了不存在的资源同口径——属请求侧错误但不属值域
// 校验）；守卫保护类 → 403（操作被禁止而非参数错误；例外：拒绝的是请求本身
// 的值域——撤销自身超管角色 101023、页面入口归属随页面 101032——映射 400）；
// 并发占用类 → 409（状态冲突，稍后重试）；仅内部错误保持 500。
var RolesNotFound = xcode.NewWithHTTPStatus(101002, http.StatusNotFound, "角色不存在")
var PermissionsNotFound = xcode.NewWithHTTPStatus(101003, http.StatusNotFound, "权限点不存在")
var RoleTitleInvalid = xcode.NewWithHTTPStatus(101004, http.StatusBadRequest, "角色名非法")
var RoleStateInvalid = xcode.NewWithHTTPStatus(101005, http.StatusBadRequest, "角色状态非法")
var RoleDataScopeInvalid = xcode.NewWithHTTPStatus(101006, http.StatusBadRequest, "数据权限范围非法")
var RoleTitleExists = xcode.NewWithHTTPStatus(101007, http.StatusBadRequest, "角色名已存在")
var MenusNotFound = xcode.NewWithHTTPStatus(101008, http.StatusNotFound, "菜单不存在")
var MenuTitleInvalid = xcode.NewWithHTTPStatus(101009, http.StatusBadRequest, "菜单名非法")
var MenuStateInvalid = xcode.NewWithHTTPStatus(101010, http.StatusBadRequest, "菜单状态非法")
var DeptNotFound = xcode.NewWithHTTPStatus(101011, http.StatusNotFound, "部门不存在")
var DeptHasChildren = xcode.NewWithHTTPStatus(101012, http.StatusBadRequest, "部门存在子部门，不可删除")
var DeptScopeInvalid = xcode.NewWithHTTPStatus(101013, http.StatusBadRequest, "数据权限范围非法")
var DeptTitleInvalid = xcode.NewWithHTTPStatus(101014, http.StatusBadRequest, "部门名非法")
var DeptStateInvalid = xcode.NewWithHTTPStatus(101015, http.StatusBadRequest, "部门状态非法")
var SyncOccupied = xcode.NewWithHTTPStatus(101016, http.StatusConflict, "权限点同步已在执行中，请稍后重试")
var MenuTypeInvalid = xcode.NewWithHTTPStatus(101017, http.StatusBadRequest, "菜单类型非法")
var RbacUserNotFound = xcode.NewWithHTTPStatus(101018, http.StatusNotFound, "用户不存在")
var DeptPrimaryInvalid = xcode.NewWithHTTPStatus(101019, http.StatusBadRequest, "主部门绑定非法：至多设置一个主部门")
var PermissionTypeInvalid = xcode.NewWithHTTPStatus(101020, http.StatusBadRequest, "权限点类型非法")
var RoleSuperProtected = xcode.NewWithHTTPStatus(101021, http.StatusForbidden, "保留角色 super 受保护，禁止该操作")
var SuperHolderProtected = xcode.NewWithHTTPStatus(101022, http.StatusForbidden, "不能移除最后一个 super 角色持有人")
var RoleSelfSuperRevokeDenied = xcode.NewWithHTTPStatus(101023, http.StatusBadRequest, "不能移除当前登录账号的超级管理员角色")
var RoleSuperPrivilegeRequired = xcode.NewWithHTTPStatus(101024, http.StatusForbidden, "仅超级管理员可分配或调整超级管理员角色")
var AuthorizationExceedsActor = xcode.NewWithHTTPStatus(101025, http.StatusForbidden, "仅超级管理员可授予自身未持有的权限点")
var RoleGrantExceedsActor = xcode.NewWithHTTPStatus(101026, http.StatusForbidden, "仅超级管理员可分配自身未持有的角色")
var MenuParentCycle = xcode.NewWithHTTPStatus(101027, http.StatusBadRequest, "不能将菜单移动到自身或子菜单下")
var MenuHasChildren = xcode.NewWithHTTPStatus(101028, http.StatusBadRequest, "菜单下存在子菜单，请先删除子菜单")
var MenuEntryPermissionRequired = xcode.NewWithHTTPStatus(101029, http.StatusBadRequest, "页面入口权限点须随页面一并授权")
var PermissionTitleInvalid = xcode.NewWithHTTPStatus(101030, http.StatusBadRequest, "权限点名称不能为空且不超过 64 个字符")
var PermissionStateInvalid = xcode.NewWithHTTPStatus(101031, http.StatusBadRequest, "权限点状态不合法")
var PermissionMenuLocked = xcode.NewWithHTTPStatus(101032, http.StatusBadRequest, "该权限点是页面入口，归属随页面不可修改")
