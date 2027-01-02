package stream

import "github.com/gomooth/xerror"

// DemoRequest 事件流演示端点的查询参数。
type DemoRequest struct {
	// Count 推送的 tick 帧数；缺省 3，范围 1–10。
	Count *int `form:"count" json:"count,omitempty"`
}

// Validate 简单类型校验：范围 1–10（缺省放行，缺省值由控制器取）。
func (r *DemoRequest) Validate() error {
	if r.Count != nil && (*r.Count < 1 || *r.Count > 10) {
		return xerror.New("count 须为 1 到 10 的整数")
	}
	return nil
}
