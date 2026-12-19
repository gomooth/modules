package audit

// ListRequest 审计查询入参（GET query 绑定）。start/end 接受
// "2006-01-02 15:04:05" / "2006-01-02" / RFC3339；date-only 的 end 取当日末
// （23:59:59，「end=某日」直觉上含当日）。
type ListRequest struct {
	Page     int    `form:"page" json:"page"`
	PageSize int    `form:"page_size" json:"page_size"`
	UserID   uint   `form:"user_id" json:"user_id"`
	Route    string `form:"route" json:"route"`
	Start    string `form:"start" json:"start"`
	End      string `form:"end" json:"end"`
}
