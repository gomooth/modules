package domainaudit

// ListRequest 领域审计检索入参（GET query 绑定；form 与 json 同名标签供 tygo，
// json 标签带 omitempty——请求结构只解码，让生成的前端类型把可以不传的参数标
// 为可选）。start/end 接受 "2006-01-02 15:04:05" / "2006-01-02" / RFC3339；
// date-only 的 end 取次日零点开边界（created_at < 次日 00:00，「end=某日」直觉
// 上含当日，亚秒行也命中）；start 晚于 end 报 10001。account 为模糊匹配（按字
// 面转义）。
type ListRequest struct {
	Page       int    `form:"page" json:"page,omitempty"`
	PageSize   int    `form:"page_size" json:"page_size,omitempty"`
	ObjectType string `form:"object_type" json:"object_type,omitempty"`
	ObjectID   string `form:"object_id" json:"object_id,omitempty"`
	ActionType string `form:"action_type" json:"action_type,omitempty"`
	ActorID    uint   `form:"actor_id" json:"actor_id,omitempty"`
	Account    string `form:"account" json:"account,omitempty"`
	Start      string `form:"start" json:"start,omitempty"`
	End        string `form:"end" json:"end,omitempty"`
}

// ExportRequest 领域审计导出入参（GET query 绑定）：同筛选条件 + format
// （csv|json，缺省 csv）。
type ExportRequest struct {
	ObjectType string `form:"object_type" json:"object_type,omitempty"`
	ObjectID   string `form:"object_id" json:"object_id,omitempty"`
	ActionType string `form:"action_type" json:"action_type,omitempty"`
	ActorID    uint   `form:"actor_id" json:"actor_id,omitempty"`
	Account    string `form:"account" json:"account,omitempty"`
	Start      string `form:"start" json:"start,omitempty"`
	End        string `form:"end" json:"end,omitempty"`
	Format     string `form:"format" json:"format,omitempty"`
}
