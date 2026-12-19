package permissions

import (
	"github.com/gomooth/pkg/http/httpmodel"
)

// PermissionEntity 权限点响应模型。
type PermissionEntity struct {
	httpmodel.ResponseModel `tstype:"-,extends"`

	Type   uint8  `json:"type"`
	Title  string `json:"title"`
	Method string `json:"method"`
	Path   string `json:"path"`
	State  int8   `json:"state"`
	MenuID *uint  `json:"menuId"`
}

// SyncResult 权限点同步结果（HTTP 出口——core.SyncStats 的并集形态）。
type SyncResult struct {
	Created       int   `json:"created"`
	Updated       int   `json:"updated"`
	Exists        int   `json:"exists"`
	Merged        int64 `json:"merged"`
	MovedBindings int64 `json:"movedBindings"`
}
