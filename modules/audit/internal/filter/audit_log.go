package filter

import "time"

// AuditLog 审计查询过滤（零值=不筛选；时间区间边界，指针 nil=不限）。
type AuditLog struct {
	UserID uint
	Route  string
	Start  *time.Time
	End    *time.Time
	// EndExclusive 上界开边界：date-only end 的次日零点形态（created_at <
	// 次日零点，亚秒行也命中）；false 为闭区间（created_at <= end）。
	EndExclusive bool
}
