package departments

import (
	"github.com/gomooth/pkg/http/httpmodel"
)

// CreateRequest 创建部门参数。
type CreateRequest struct {
	ParentID uint   `json:"parentId"`
	Title    string `json:"title"`
	Sort     int    `json:"sort"`
	State    int8   `json:"state"`
}

func (in *CreateRequest) Validate() error {
	if len(in.Title) == 0 || len(in.Title) > 64 {
		return errTitleInvalid
	}
	if in.State != 0 && in.State != 1 {
		return errStateInvalid
	}
	return nil
}

// ModifyRequest 修改部门。
type ModifyRequest struct {
	CreateRequest `tstype:"-,extends"`
}

// ReplaceUserDepartmentsRequest 用户-部门绑定全量替换。
type ReplaceUserDepartmentsRequest struct {
	// Departments 主部门在前；首条 is_primary=true，其余 false（前端树勾选+主部门标记形态）
	Departments []UserDepartmentItem `json:"departments"`
}

// UserDepartmentItem 绑定项。
type UserDepartmentItem struct {
	DepartmentID uint `json:"departmentId"`
	IsPrimary    bool `json:"isPrimary"`
}

// RoleScopeRequest 角色 data_scope 与自定义部门集设置。
type RoleScopeRequest struct {
	DataScope     uint8  `json:"dataScope"`
	DepartmentIDs []uint `json:"departmentIds"`
}

// TreeRequest 树查询（保留分页参数形态一致性）。
type TreeRequest struct {
	httpmodel.SearchRequest `tstype:"-,extends"`
}

// Validate 请求校验：主部门至多一条（零条放行，保持现状语义）。
func (in *ReplaceUserDepartmentsRequest) Validate() error {
	primary := 0
	for _, it := range in.Departments {
		if it.IsPrimary {
			primary++
		}
	}
	if primary > 1 {
		return errDeptPrimaryInvalid
	}
	return nil
}
