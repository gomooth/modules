package filter

import (
	"server-api/modules/rbac/internal/attr"
)

// Permission 权限点列表过滤（零值不筛）。
type Permission struct {
	Type     *attr.PermissionType `form:"type"`
	Method   string               `form:"method"`
	PathLike string               `form:"pathLike"`
	State    *int8                `form:"state"`
}

// Menu 菜单列表过滤（零值不筛）。
type Menu struct {
	TitleLike string `form:"titleLike"`
	State     *int8  `form:"state"`
}

// Department 部门列表过滤（零值不筛）。
type Department struct {
	TitleLike string `form:"titleLike"`
	State     *int8  `form:"state"`
}
