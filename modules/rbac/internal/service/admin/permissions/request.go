package permissions

import (
	"strings"
	"unicode/utf8"

	"github.com/gomooth/pkg/http/httpmodel"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
)

// pageSizeLimit 分页单页上限（防全表拖库；超出按参数错误拒绝）。
const pageSizeLimit = 500

// PaginateRequest 分页查询参数。
type PaginateRequest struct {
	httpmodel.SearchRequest `tstype:"-,extends"`

	FilterType     *uint8 `form:"type" json:"type,omitempty"`
	FilterMethod   string `form:"method" json:"method,omitempty"`
	FilterPathLike string `form:"pathLike" json:"pathLike,omitempty"`
	FilterState    *int8  `form:"state" json:"state,omitempty"`
}

// Validate 请求校验：单页上限 500。
func (in *PaginateRequest) Validate() error {
	if in.Limit > pageSizeLimit {
		return xerror.NewXCode(xcode.RequestParamError, "单页上限 500")
	}
	return nil
}

// FilterTypeValue 供 service 转换（指针零值=不筛）。
func (in *PaginateRequest) FilterTypeValue() *uint8 { return in.FilterType }

// ModifyPermissionRequest 修改参数：名称与启停为全量替换（method/path/type
// 不开放编辑——授权链身份字段恒由同步管理）；归属菜单三态——省略/null 不改；
// 0 钉为未归属；>0 归属（菜单须存在）。
type ModifyPermissionRequest struct {
	Title  string `json:"title"`
	State  int8   `json:"state"`
	MenuID *uint  `json:"menuId"`
}

// Validate 请求校验：title 去首尾空白后 rune 数 1–64（纯空白视同空标题）→
// 101030；state ∈ {0,1} → 101031。落库与回显均为去空白后的标题（见
// Service.Modify）。
func (in *ModifyPermissionRequest) Validate() error {
	if n := utf8.RuneCountInString(strings.TrimSpace(in.Title)); n < 1 || n > 64 {
		return errTitleInvalid
	}
	if in.State != 0 && in.State != 1 {
		return errStateInvalid
	}
	return nil
}
