// Package filter rbac 模块列表过滤器（零值不筛；批量/模糊/指针语义见
// repository-standard）。
package filter

// Role 角色列表过滤（零值不筛）。
type Role struct {
	TitleLike string `form:"titleLike"`
	State     *int8  `form:"state"`
}
