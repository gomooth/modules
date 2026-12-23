package domainaudit

import "time"

// Item 领域审计日志查询行（Before/After 为快照 JSON 原文）。
type Item struct {
	ID         uint      `json:"id"`
	ActorID    uint      `json:"actorId"`
	Account    string    `json:"account"`
	IP         string    `json:"ip"`
	RequestID  string    `json:"requestId"`
	ActionType string    `json:"actionType"`
	ObjectType string    `json:"objectType"`
	ObjectID   string    `json:"objectId"`
	Before     string    `json:"before"`
	After      string    `json:"after"`
	CreatedAt  time.Time `json:"createdAt"`
}

// ListResponse 分页列表响应（Total + 当前页 Items）。
type ListResponse struct {
	Total int64  `json:"total"`
	Items []Item `json:"items"`
}

// FacetsResponse 筛选项响应（两词表非空去重升序；空表返回空切片非 null）。
type FacetsResponse struct {
	ObjectTypes []string `json:"objectTypes"`
	ActionTypes []string `json:"actionTypes"`
}
