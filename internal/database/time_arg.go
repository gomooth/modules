package database

import (
	"time"

	"gorm.io/gorm"
)

// sqliteTimeLayout sqlite 形态时间文本的落盘形态：modernc.org/sqlite 驱动对
// time.Time 的缺省写形态即 Go 的 String() 形态（DSN 未配 _time_format 时），
// 与落盘文本同构可比的参数按此格式化（形态实测见 TestSQLiteTimeColumnTextLayout）。
// 行值可能带 " m=+…" 单调钟读数尾缀（调用方直传 time.Now() 即如此），参数侧
// 无对应值，不参与格式化。
const sqliteTimeLayout = "2006-01-02 15:04:05.999999999 -0700 MST"

// TimeArg 时间比较参数的方言适配：sqlite 驱动把 time.Time 按值自身偏移落成
// TEXT（Go String() 形态，见 sqliteTimeLayout）；gorm 自动时间戳为本地时刻
// （NowFunc 缺省取 time.Now().Local()，.Local() 剥单调钟——自动写入行无尾缀，
// 对参数四算子行为全对），业务直传的时刻按值自身偏移。参数偏移与行偏移不
// 一致（调用方给 UTC 时刻即如此）即退化为跨偏移的字符串比较、日界附近的行
// 漏检（宿主机 TZ≠UTC 时时间过滤失效）。sqlite 形态下把参数格式化成本地
// 偏移的同构文本：无尾缀行同刻逐字相等；带尾缀行（业务直传 time.Now() 的列）
// 恒大于同刻参数——`>=`/`<` 边界不受影响，`<=`/`>` 同刻纳秒相等时各偏一行。
// MySQL/PG 形态参数仍传 time.Time（驱动按时间类型比较，偏移无碍）。前提是
// 库内时间均为同一进程时区写入（部署常态），且时区无 DST（或比较不落回拨
// 重叠时段——重叠小时内文本序≠时刻序）。
func TimeArg(db *gorm.DB, t time.Time) any {
	if db.Name() == "sqlite" {
		return t.In(time.Local).Format(sqliteTimeLayout)
	}
	return t
}
