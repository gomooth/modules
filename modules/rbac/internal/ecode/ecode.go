// Package ecode rbac 模块私有错误码（ ，号段 101xxx）。
// 通用 3xxx/4xxx 见 shared/ecode；本模块码从 101001 起递增。
package ecode

import "github.com/gomooth/xerror/xcode"

// NOTE: 模块业务错误码（101xxx 段，文案登记进模块 langs/）
// 新码按数值升序在此之后递增（langs 键序守护同口径）。

var RbacInternalError = xcode.NewWithMessage(101001, "rbac 模块内部错误")
var RolesNotFound = xcode.NewWithMessage(101002, "角色不存在")
var PermissionsNotFound = xcode.NewWithMessage(101003, "权限点不存在")
var RoleTitleInvalid = xcode.NewWithMessage(101004, "角色名非法")
var RoleStateInvalid = xcode.NewWithMessage(101005, "角色状态非法")
var RoleDataScopeInvalid = xcode.NewWithMessage(101006, "数据权限范围非法")
var RoleTitleExists = xcode.NewWithMessage(101007, "角色名已存在")
var MenusNotFound = xcode.NewWithMessage(101008, "菜单不存在")
var MenuTitleInvalid = xcode.NewWithMessage(101009, "菜单名非法")
var MenuStateInvalid = xcode.NewWithMessage(101010, "菜单状态非法")
var DeptNotFound = xcode.NewWithMessage(101011, "部门不存在")
var DeptHasChildren = xcode.NewWithMessage(101012, "部门存在子部门，不可删除")
var DeptScopeInvalid = xcode.NewWithMessage(101013, "数据权限范围非法")
var DeptTitleInvalid = xcode.NewWithMessage(101014, "部门名非法")
var DeptStateInvalid = xcode.NewWithMessage(101015, "部门状态非法")
