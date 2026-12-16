package permissions

import (
	"github.com/gomooth/pkg/http/httpmodel"
)

// entity 权限点响应模型。
type entity struct {
	httpmodel.ResponseModel

	Type   uint8  `json:"type"`
	Title  string `json:"title"`
	Method string `json:"method"`
	Path   string `json:"path"`
	State  int8   `json:"state"`
	MenuID *uint  `json:"menuId"`
}
