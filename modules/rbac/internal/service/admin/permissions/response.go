package permissions

import (
	"github.com/gomooth/pkg/http/httpmodel"
)

// entity 权限点响应模型。
type entity struct {
	httpmodel.ResponseModel

	Type   uint8  `json:"type" copy:"Type"`
	Title  string `json:"title" copy:"Title"`
	Method string `json:"method" copy:"Method"`
	Path   string `json:"path" copy:"Path"`
	State  int8   `json:"state" copy:"State"`
}
