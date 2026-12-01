package filter

import "time"

// AuditLog 审计查询过滤（零值=不筛选；时间为闭区间边界，指针 nil=不限）。
type AuditLog struct {
	UserID uint
	Route  string
	Start  *time.Time
	End    *time.Time
}
