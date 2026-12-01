package roles

import (
	"github.com/gomooth/pkg/http/httpmodel"
)

// entity 角色响应模型（能力包私有，经 Controller 透传给 restful 框架）。
type entity struct {
	httpmodel.ResponseModel

	Title     string `json:"title" copy:"Title"`
	Remark    string `json:"remark" copy:"Remark"`
	State     int8   `json:"state" copy:"State"`
	DataScope uint8  `json:"dataScope" copy:"DataScope"`
}

// roleBrief 角色简要（绑定列表/profile 出口形态）。
type roleBrief struct {
	httpmodel.ResponseModel

	Title string `json:"title" copy:"Title"`
	State int8   `json:"state" copy:"State"`
}

// permBrief 权限点简要（角色权限列表/profile 出口形态）。
type permBrief struct {
	httpmodel.ResponseModel

	Type   uint8  `json:"type" copy:"Type"`
	Title  string `json:"title" copy:"Title"`
	Method string `json:"method" copy:"Method"`
	Path   string `json:"path" copy:"Path"`
}

// ProfileEntity 当前登录者的角色与权限集（前端路由判定数据源）。
// IsSuper=true 表示超管（title=super 保留名，全权语义——前端动态路由
// 对超管放行全部菜单，勿只依赖 permissions 数组：超管权限集为全放行
// 短路、数组可为空）。
type ProfileEntity struct {
	Roles       []*roleBrief `json:"roles"`
	Permissions []*permBrief `json:"permissions"`
	IsSuper     bool         `json:"isSuper"`
}
