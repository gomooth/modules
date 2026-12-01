package permissions

import (
	"github.com/gomooth/pkg/http/httpmodel"
)

// PaginateRequest 分页查询参数。
type PaginateRequest struct {
	httpmodel.SearchRequest

	FilterType     *uint8 `form:"type"`
	FilterMethod   string `form:"method"`
	FilterPathLike string `form:"pathLike"`
	FilterState    *int8  `form:"state"`
}

// FilterTypeValue 供 service 转换（指针零值=不筛）。
func (in *PaginateRequest) FilterTypeValue() *uint8 { return in.FilterType }
