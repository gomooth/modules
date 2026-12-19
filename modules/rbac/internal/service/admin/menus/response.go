package menus

import (
	"github.com/gomooth/pkg/http/httpmodel"
)

// MenuNode 菜单树节点（树形响应与 profile 出口形态）。
type MenuNode struct {
	ID           uint       `json:"id"`
	ParentID     uint       `json:"parentId"`
	Title        string     `json:"title"`
	Type         uint8      `json:"type"`
	Path         string     `json:"path"`
	PermissionID uint       `json:"permissionId"`
	Sort         int        `json:"sort"`
	Hidden       bool       `json:"hidden"`
	State        int8       `json:"state"`
	Children     []MenuNode `json:"children"`
}

// MenuEntity 菜单平铺响应（CRUD 单资源）。
type MenuEntity struct {
	httpmodel.ResponseModel `tstype:"-,extends"`

	ParentID     uint   `json:"parentId"`
	Title        string `json:"title"`
	Type         uint8  `json:"type"`
	Path         string `json:"path"`
	PermissionID uint   `json:"permissionId"`
	Sort         int    `json:"sort"`
	Hidden       bool   `json:"hidden"`
	State        int8   `json:"state"`
}
