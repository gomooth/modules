package filter

import "time"

// DomainAuditLog 领域审计日志查询过滤（零值=不筛选；时间为时间边界——指针
// nil=不限，EndExclusive 为真时 End 为开边界）。
type DomainAuditLog struct {
	ObjectType  string
	ObjectID    string
	ActionType  string
	ActorID     uint
	AccountLike string
	Start       *time.Time
	End         *time.Time
	// EndExclusive 端点语义：true 时 End 为开区间（created_at < End），false
	//（缺省）时闭区间（created_at <= End）。
	EndExclusive bool
}
