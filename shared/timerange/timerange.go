// Package timerange 时间区间查询参数的解析与边界语义（shared 跨面横切，零
// gorm、零模块 import）。
//
// 口径：
//   - 三种合法写法，本地时区解析："2006-01-02 15:04:05"、"2006-01-02"、
//     RFC3339，依次尝试、首个成功者生效；
//   - start 恒按原样解析、闭边界（created_at >= start）；
//   - end 的含当日语义：date-only 解析为次日零点并置开边界（created_at < 次日
//     零点——23:59:59.5 等亚秒行也命中），带时刻/RFC3339 保持闭区间
//     （created_at <= end）；
//   - start 晚于 end 拦下：闭区间 end 按 start > end 判；开边界 end（date-only
//     的次日零点）按 start >= end 判；
//   - 错误统一携带业务码 10001（shared/ecode 通用请求错），调用方直接透传、
//     不另行包装。
package timerange

import (
	"time"

	"github.com/gomooth/xerror"

	"server-api/shared/ecode"
)

// layouts 时间参数的三种合法写法（本地时区）。
var layouts = []string{"2006-01-02 15:04:05", "2006-01-02", time.RFC3339}

// ParseStart 解析区间下界 start（本地时区三格式；原样解析、恒闭边界）。
// 解析失败返回业务码 10001 的错误（调用方直接透传，不另行包装）。
func ParseStart(s string) (time.Time, error) {
	t, _, err := parse(s, false)
	return t, err
}

// ParseEnd 解析区间上界 end（本地时区三格式）：date-only 应用含当日语义——
// 解析为次日零点并返回 exclusive=true（半开边界，created_at < 次日零点）；
// 带时刻/RFC3339 保持闭区间（exclusive=false，created_at <= end）。解析失败
// 返回业务码 10001 的错误。
func ParseEnd(s string) (t time.Time, exclusive bool, err error) {
	return parse(s, true)
}

// CheckOrder 校验区间先后：start 晚于 end 报业务码 10001。闭区间 end 按
// start > end 判；开边界 end（date-only 的次日零点）按 start >= end 判。任一端
// 缺省（nil）放行——缺端补齐语义归调用方。
func CheckOrder(start, end *time.Time, endExclusive bool) error {
	if start == nil || end == nil {
		return nil
	}
	if (endExclusive && !start.Before(*end)) || (!endExclusive && start.After(*end)) {
		return xerror.NewXCode(ecode.ErrorBadRequest)
	}
	return nil
}

// parse 三格式解析（本地时区）；upperBound 为真时 date-only 取次日零点开边界。
func parse(s string, upperBound bool) (time.Time, bool, error) {
	for _, layout := range layouts {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			if layout == "2006-01-02" && upperBound {
				return t.AddDate(0, 0, 1), true, nil
			}
			return t, false, nil
		}
	}
	return time.Time{}, false, xerror.NewXCode(ecode.ErrorBadRequest)
}
