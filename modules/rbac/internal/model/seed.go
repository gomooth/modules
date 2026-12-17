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
	// Menus 菜单绑定引用集（菜单前端路由 path，如 "/apps"；建角色时按 path 解析
	// 为菜单行 id 写 role_menus——非 super 用户的 profile 菜单树由 role_menus
	// 驱动，无绑定的预置角色登录后菜单为空）；缺行引用跳过不阻断。
	Menus []string
	// Permissions 权限点引用集（"METHOD /path"，形态同 MenuSeed.Permission）；
	// 缺行引用跳过不阻断。
	Permissions []string
}

// NormalizeAPIPoint API 权限点归一键：method + 单空格 + 去端口段的 path——目录
// 隔离 "/admin/<模块>/..." 与域名隔离 "/<模块>/..." 两种注册形态归一为同一键。
func NormalizeAPIPoint(method, path string) string {
	return method + " " + strings.TrimPrefix(path, "/admin")
}

// APIPointPathVariants 一个业务路由 path 的两种端口隔离形态（含入参形态）：
// 目录隔离 "/admin/<模块>/..." 与域名隔离 "/<模块>/..." 互为同义——库内行
// 的形态随部署的端口隔离配置，两形态都查才能任一字面形态命中。
func APIPointPathVariants(path string) []string {
	if strings.HasPrefix(path, "/admin/") {
		return []string{path, strings.TrimPrefix(path, "/admin")}
	}
	return []string{path, "/admin" + path}
}
