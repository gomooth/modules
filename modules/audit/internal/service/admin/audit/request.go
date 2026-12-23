package audit

// ListRequest 审计查询入参（GET query 绑定；json 标签带 omitempty——请求结构
// 只解码，让生成的前端类型把可以不传的参数标为可选）。start/end 接受
// "2006-01-02 15:04:05" / "2006-01-02" / RFC3339；date-only 的 end 解析为次日
// 零点并置开边界（含当日整天，亚秒行也命中），带时刻/RFC3339 保持闭区间。
type ListRequest struct {
	Page     int    `form:"page" json:"page,omitempty"`
	PageSize int    `form:"page_size" json:"page_size,omitempty"`
	UserID   uint   `form:"user_id" json:"user_id,omitempty"`
	Route    string `form:"route" json:"route,omitempty"`
	Start    string `form:"start" json:"start,omitempty"`
	End      string `form:"end" json:"end,omitempty"`
}
