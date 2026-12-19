package menus

import (
	"server-api/modules/rbac/internal/attr"
)

// CreateRequest 创建菜单参数。
type CreateRequest struct {
	ParentID     uint   `json:"parentId"`
	Title        string `json:"title"`
	Type         uint8  `json:"type"`
	Path         string `json:"path"`
	PermissionID uint   `json:"permissionId"`
	Sort         int    `json:"sort"`
	Hidden       bool   `json:"hidden"`
	State        int8   `json:"state"`
}

func (in *CreateRequest) Validate() error {
	if len(in.Title) == 0 || len(in.Title) > 64 {
		return errTitleInvalid
	}
	if in.State != 0 && in.State != 1 {
		return errStateInvalid
	}
	if _, err := attr.ParseMenuType(in.Type); err != nil {
		return errMenuTypeInvalid
	}
	return nil
}

// ModifyRequest 修改菜单（复用创建校验）。
type ModifyRequest struct {
	CreateRequest `tstype:"-,extends"`
}

// TreeRequest 树查询参数（includeDisabled=含停用节点全树——不走缓存直查）。
type TreeRequest struct {
	IncludeDisabled bool `form:"includeDisabled" json:"includeDisabled,omitempty"`
}
