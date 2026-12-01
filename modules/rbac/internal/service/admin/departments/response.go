package departments

import (
	"github.com/gomooth/pkg/http/httpmodel"
)

// DeptNode 部门树节点。
type DeptNode struct {
	ID       uint       `json:"id"`
	ParentID uint       `json:"parentId"`
	Title    string     `json:"title"`
	Sort     int        `json:"sort"`
	Children []DeptNode `json:"children"`
}

// entity 部门平铺响应。
type entity struct {
	httpmodel.ResponseModel

	ParentID uint   `json:"parentId" copy:"ParentID"`
	Title    string `json:"title" copy:"Title"`
	Sort     int    `json:"sort" copy:"Sort"`
	State    int8   `json:"state" copy:"State"`
}
