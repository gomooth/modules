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
	Children     []MenuNode `json:"children"`
}

// entity 菜单平铺响应（CRUD 单资源）。
type entity struct {
	httpmodel.ResponseModel

	ParentID     uint   `json:"parentId" copy:"ParentID"`
	Title        string `json:"title" copy:"Title"`
	Type         uint8  `json:"type" copy:"Type"`
	Path         string `json:"path" copy:"Path"`
	PermissionID uint   `json:"permissionId" copy:"PermissionID"`
	Sort         int    `json:"sort" copy:"Sort"`
	Hidden       bool   `json:"hidden" copy:"Hidden"`
	State        int8   `json:"state" copy:"State"`
}
