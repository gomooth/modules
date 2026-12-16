package model

import (
	"strings"

	"server-api/modules/rbac/internal/attr"
)

// MenuSeed 菜单树种子节点（宿主经根包 RegisterDefaultSeed 注入；菜单表为空时
// 一次性建线的数据源）。建出的行恒启用；入口权限点仅页面节点解析。
type MenuSeed struct {
	Title string
	Type  attr.MenuType
	Path  string
	// Permission 页面入口权限点引用 "METHOD /path"：目录隔离（含 /admin 端口段）
	// 与域名隔离两种路径形态均可——解析时经 NormalizeAPIPoint 归一；空=无入口。
	Permission string
	Sort       int
	Hidden     bool
	Children   []MenuSeed
}

// RoleSeed 预置角色种子（按名含软删不存在才建；建出的角色启用态）。
type RoleSeed struct {
	Title  string
	Remark string
	// DataScope 数据权限范围：未设（0）取最窄的本部门；自定义范围（种子不携带
	// 部门集）与非法值建线报参数错误。
	DataScope attr.DataScope
	// Permissions 权限点引用集（"METHOD /path"，形态同 MenuSeed.Permission）；
	// 缺行引用跳过不阻断。
	Permissions []string
}

// NormalizeAPIPoint API 权限点归一键：method + 单空格 + 去端口段的 path——目录
// 隔离 "/admin/<模块>/..." 与域名隔离 "/<模块>/..." 两种注册形态归一为同一键。
func NormalizeAPIPoint(method, path string) string {
	return method + " " + strings.TrimPrefix(path, "/admin")
}
