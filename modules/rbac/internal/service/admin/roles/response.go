package roles

import (
	"github.com/gomooth/pkg/http/httpmodel"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
)

// RoleEntity 角色响应模型（经 Controller 透传给 restful 框架）。
type RoleEntity struct {
	httpmodel.ResponseModel `tstype:"-,extends"`

	Title     string `json:"title"`
	Remark    string `json:"remark"`
	State     int8   `json:"state"`
	DataScope uint8  `json:"dataScope"`
}

// RoleBrief 角色简要（绑定列表/profile 出口形态）。
type RoleBrief struct {
	httpmodel.ResponseModel `tstype:"-,extends"`

	Title string `json:"title"`
	State int8   `json:"state"`
}

// PermBrief 权限点简要（角色权限列表/profile 出口形态）。
type PermBrief struct {
	httpmodel.ResponseModel `tstype:"-,extends"`

	Type   uint8  `json:"type"`
	Title  string `json:"title"`
	Method string `json:"method"`
	Path   string `json:"path"`
}

// ProfileEntity 当前登录者的角色与权限集（前端路由判定数据源）。
// IsSuper=true 表示超管（title=super 保留名，全权语义——前端动态路由
// 对超管放行全部菜单，勿只依赖 permissions 数组：超管权限集为全放行
// 短路、数组可为空）。
type ProfileEntity struct {
	Roles       []RoleBrief `json:"roles"`
	Permissions []PermBrief `json:"permissions"`
	IsSuper     bool        `json:"isSuper"`
}

// AuthorizationSnapshot 角色授权（请求体与响应体同形）：菜单 id 集与权限点
// id 集（响应升序、空集为空数组）。PUT 为全量替换语义，空集=清空对应绑定；
// 勾选页面须连同其入口权限点一并授权。
type AuthorizationSnapshot struct {
	MenuIDs       []uint `json:"menuIds"`
	PermissionIDs []uint `json:"permissionIds"`
}

// Validate 请求校验：菜单与权限点 id 必须为正（空列表=清空绑定，放行）。
func (in *AuthorizationSnapshot) Validate() error {
	for _, ids := range [][]uint{in.MenuIDs, in.PermissionIDs} {
		for _, id := range ids {
			if id == 0 {
				return xerror.NewXCode(xcode.RequestParamError, "菜单与权限点 id 必须大于 0")
			}
		}
	}
	return nil
}
