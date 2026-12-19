package roles

import (
	"github.com/gomooth/pkg/http/httpmodel"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/modules/rbac/internal/attr"
)

// PaginateRequest 分页查询参数。
type PaginateRequest struct {
	httpmodel.SearchRequest `tstype:"-,extends"`

	FilterTitleLike string `form:"titleLike" json:"titleLike,omitempty"`
	FilterState     *int8  `form:"state" json:"state,omitempty"`
}

// CreateRequest 创建参数。
type CreateRequest struct {
	Title     string         `json:"title"`
	Remark    string         `json:"remark"`
	State     int8           `json:"state"`
	DataScope attr.DataScope `json:"dataScope"`
}

func (in *CreateRequest) Validate() error {
	if len(in.Title) == 0 || len(in.Title) > 64 {
		return errTitleInvalid
	}
	if in.State != 0 && in.State != 1 {
		return errStateInvalid
	}
	if _, err := attr.ParseDataScope(uint8(in.DataScope)); err != nil {
		return errDataScopeInvalid
	}
	return nil
}

// ModifyRequest 修改参数（复用创建参数的字段与校验）。
type ModifyRequest struct {
	CreateRequest `tstype:"-,extends"`
}

func (in *ModifyRequest) Validate() error {
	if err := in.CreateRequest.Validate(); nil != err {
		return err
	}
	return nil
}

// ReplaceUserRolesRequest 用户-角色全量替换。
type ReplaceUserRolesRequest struct {
	RoleIDs []uint `json:"roleIds"`
}

// Validate 请求校验：角色 id 必须为正（空列表=清空绑定，放行）。
func (in *ReplaceUserRolesRequest) Validate() error {
	for _, id := range in.RoleIDs {
		if id == 0 {
			return xerror.NewXCode(xcode.RequestParamError)
		}
	}
	return nil
}

// ReplaceUserPermissionsRequest 用户直授权限全量替换（仅直授集；经角色获得的
// 权限点不经此接口）。
type ReplaceUserPermissionsRequest struct {
	PermissionIDs []uint `json:"permissionIds"`
}

// Validate 请求校验：权限点 id 必须为正（空列表=清空直授，放行）。
func (in *ReplaceUserPermissionsRequest) Validate() error {
	for _, id := range in.PermissionIDs {
		if id == 0 {
			return xerror.NewXCode(xcode.RequestParamError, "权限点 id 必须大于 0")
		}
	}
	return nil
}
