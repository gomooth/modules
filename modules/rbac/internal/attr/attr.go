// Package attr rbac 模块枚举与属性（模块私有）。
package attr

import (
	"fmt"

	"github.com/gomooth/xerror"
)

// PermissionType 权限点类型（type 维度可扩——L2 菜单/L3 数据/L4 演进位）。
type PermissionType uint8

const (
	PermissionTypeAPI  PermissionType = iota + 1 // API 点（method+path）
	PermissionTypeMenu                           // 菜单点（L2，role_menus 关联）
	PermissionTypeData                           // 数据点（L3，scope 策略锚）
)

var _permissionTypeTitleMap = map[PermissionType]string{
	PermissionTypeAPI:  "API",
	PermissionTypeMenu: "菜单",
	PermissionTypeData: "数据",
}

func (x PermissionType) String() string {
	if s, ok := _permissionTypeTitleMap[x]; ok {
		return s
	}
	return "未定义"
}

// ParsePermissionType 安全解析。
func ParsePermissionType(val uint8) (PermissionType, error) {
	x := PermissionType(val)
	if _, ok := _permissionTypeTitleMap[x]; !ok {
		return 0, xerror.New(fmt.Sprintf("未知权限点类型: %d", val))
	}
	return x, nil
}

// MenuType 菜单类型（前端动态路由三级形态）。
type MenuType uint8

const (
	MenuTypeDirectory MenuType = iota + 1 // 目录（布局节点）
	MenuTypePage                          // 菜单（路由页面）
	MenuTypeButton                        // 按钮（权限点绑定）
)

var _menuTypeTitleMap = map[MenuType]string{
	MenuTypeDirectory: "目录",
	MenuTypePage:      "菜单",
	MenuTypeButton:    "按钮",
}

func (x MenuType) String() string {
	if s, ok := _menuTypeTitleMap[x]; ok {
		return s
	}
	return "未定义"
}

// ParseMenuType 安全解析。
func ParseMenuType(val uint8) (MenuType, error) {
	x := MenuType(val)
	if _, ok := _menuTypeTitleMap[x]; !ok {
		return 0, xerror.New(fmt.Sprintf("未知菜单类型: %d", val))
	}
	return x, nil
}

// DataScope 数据权限范围（L3 消费；L1 建字段与枚举不堵位）。
type DataScope uint8

const (
	DataScopeAll                 DataScope = iota + 1 // 全部
	DataScopeSelfDept                                 // 本部门
	DataScopeSelfDeptAndChildren                      // 本部门及下级
	DataScopeCustom                                   // 自定义部门集（role_departments 配套）
)

var _dataScopeTitleMap = map[DataScope]string{
	DataScopeAll:                 "全部",
	DataScopeSelfDept:            "本部门",
	DataScopeSelfDeptAndChildren: "本部门及下级",
	DataScopeCustom:              "自定义部门集",
}

func (x DataScope) String() string {
	if s, ok := _dataScopeTitleMap[x]; ok {
		return s
	}
	return "未定义"
}

// ParseDataScope 安全解析。
func ParseDataScope(val uint8) (DataScope, error) {
	x := DataScope(val)
	if _, ok := _dataScopeTitleMap[x]; !ok {
		return 0, xerror.New(fmt.Sprintf("未知数据权限范围: %d", val))
	}
	return x, nil
}
