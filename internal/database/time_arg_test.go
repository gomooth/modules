package database_test

import (
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // 内嵌 tz 数据库：无系统 tzdata 的 runner 上 LoadLocation 亦可用

	"github.com/gomooth/framework/dbutil/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"server-api/internal/database"
)

// sqliteTimeLayout sqlite 形态时间文本的落盘形态（modernc.org/sqlite 对
// time.Time 的缺省写形态 = Go String() 去单调钟读数；与 TimeArg 实现一致，
// 测试内独立锚定防漂移）。
const sqliteTimeLayout = "2006-01-02 15:04:05.999999999 -0700 MST"

// timeTextProbe 落盘形态探针模型（单时间列）。
type timeTextProbe struct {
	ID         uint `gorm:"primaryKey"`
	OccurredAt time.Time
}

func (*timeTextProbe) TableName() string { return "time_text_probe" }

func newProbeDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/time_probe.db"), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	require.NoError(t, err)
	return db
}

// parseStoredText 按 sqliteTimeLayout 解析落盘文本：驱动缺省形态对带单调钟
// 读数的值（time.Now() 直传）在行尾追加 " m=+…"，参数侧无对应值——解析前照
// 驱动同款手法按 "m=" 截断。
func parseStoredText(t *testing.T, raw string) time.Time {
	t.Helper()
	if i := strings.Index(raw, "m="); i > 0 {
		raw = raw[:i]
	}
	parsed, err := time.Parse(sqliteTimeLayout, strings.TrimSpace(raw))
	require.NoError(t, err, "落盘文本应可按 sqliteTimeLayout 解析，实测: %q", raw)
	return parsed
}

// TestSQLiteTimeColumnTextLayout sqlite 时间列落盘形态探针（TimeArg 的文档依据）：
// gorm 经 sqlite 驱动写入 time.Time 后，列内文本须为 Go String() 形态
// （"2006-01-02 15:04:05.999999999 -0700 MST"，可带 " m=+…" 单调读数尾缀），
// 本地时刻写入携带写入进程的本地偏移；参数经 TimeArg 适配后与落盘文本同构
// 可比（含 UTC 时刻入参的偏移归一）。驱动改落盘形态时本探针先红，提醒同步
// TimeArg 与文档。
func TestSQLiteTimeColumnTextLayout(t *testing.T) {
	// 时区锚定：显式钉 Local 到 +08（Cleanup 复位）+ TZ 环境串同口径——UTC
	// 宿主（CI runner）上偏移断言与 UTC 归一断言不退化空跑
	sh, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err, "缺 tzdata（Asia/Shanghai），无法锚定时区形态")
	t.Setenv("TZ", "Asia/Shanghai")
	origLocal := time.Local
	time.Local = sh
	t.Cleanup(func() { time.Local = origLocal })

	db := newProbeDB(t)
	require.NoError(t, db.AutoMigrate(&timeTextProbe{}))

	localAt := time.Now() // 直传 time.Now()：落盘带单调钟尾缀（业务直传列的形态）
	localRow := timeTextProbe{OccurredAt: localAt}
	require.NoError(t, db.Create(&localRow).Error)
	utcAt := time.Now().UTC() // .UTC() 剥单调钟：落盘无尾缀
	require.NoError(t, db.Create(&timeTextProbe{OccurredAt: utcAt}).Error)

	var texts []string
	require.NoError(t, db.Raw(`SELECT CAST(occurred_at AS TEXT) FROM time_text_probe ORDER BY id`).Scan(&texts).Error)
	require.Len(t, texts, 2)

	parsedLocal := parseStoredText(t, texts[0])
	_, wantOffset := localAt.In(time.Local).Zone()
	_, gotOffset := parsedLocal.Zone()
	assert.Equal(t, wantOffset, gotOffset, "本地时刻写入应携带写入进程的本地偏移")

	parsedUTC := parseStoredText(t, texts[1])
	_, gotUTCOffset := parsedUTC.Zone()
	assert.Equal(t, 0, gotUTCOffset, "UTC 时刻写入应携带值自身偏移（+0000 UTC，按值自身偏移落盘）")

	t.Logf("落盘形态实测：本地时刻 %q；UTC 时刻 %q", texts[0], texts[1])

	// 行为级（按行 id 约束，行间互不干扰）：参数经 TimeArg 适配后与落盘文本
	// 同构可比
	countWhere := func(id uint, op string, arg any) int64 {
		t.Helper()
		var n int64
		require.NoError(t, db.Raw(`SELECT COUNT(*) FROM time_text_probe WHERE id = ? AND occurred_at `+op, id, arg).Scan(&n).Error)
		return n
	}

	// 无尾缀行（构造时刻）：与参数文本逐字同构——干净相等边界，四算子行为精确
	t0 := time.Date(2026, 12, 21, 2, 0, 0, 0, time.Local) // 日界附近：Local 02:00 = 前一日 18:00 UTC
	t0Row := timeTextProbe{OccurredAt: t0}
	require.NoError(t, db.Create(&t0Row).Error)

	var storedT0 string
	require.NoError(t, db.Raw(`SELECT CAST(occurred_at AS TEXT) FROM time_text_probe WHERE id = ?`, t0Row.ID).Scan(&storedT0).Error)
	assert.Equal(t, database.TimeArg(db, t0), storedT0, "无尾缀行应与参数文本逐字同构")

	assert.EqualValues(t, 1, countWhere(t0Row.ID, `>= ?`, database.TimeArg(db, t0)), "同刻参数（>=）应命中行")
	assert.EqualValues(t, 0, countWhere(t0Row.ID, `< ?`, database.TimeArg(db, t0)), "同刻参数（<）不应命中行")
	assert.EqualValues(t, 0, countWhere(t0Row.ID, `>= ?`, database.TimeArg(db, t0.Add(time.Second))), "晚一秒的参数（>=）不应命中行")
	// UTC 入参经偏移归一后同刻命中——两侧文本日期异日（21 vs 20），未归一即漏，
	// 判别直指「日界附近漏检」症状
	assert.EqualValues(t, 1, countWhere(t0Row.ID, `>= ?`, database.TimeArg(db, t0.In(time.UTC))), "UTC 时刻入参经偏移归一后同刻应命中行（适配存在的原因）")

	// 带尾缀行（业务直传 time.Now() 即此形态）：行 = 参数文本 + 尾缀（真前缀）
	// → 行恒大于同刻参数——`>=`/`<` 边界不受影响；`<=`/`>` 同刻纳秒相等时
	// 各偏一行，作为已知形态显式钉住（驱动改尾缀行为即红）
	assert.EqualValues(t, 1, countWhere(localRow.ID, `>= ?`, database.TimeArg(db, localAt)), "带尾缀行同刻（>=）应命中")
	assert.EqualValues(t, 0, countWhere(localRow.ID, `< ?`, database.TimeArg(db, localAt)), "带尾缀行同刻（<）不应命中")
	assert.EqualValues(t, 0, countWhere(localRow.ID, `<= ?`, database.TimeArg(db, localAt)), "带尾缀行同刻（<=）漏行——尾缀形态既定行为")
	assert.EqualValues(t, 1, countWhere(localRow.ID, `> ?`, database.TimeArg(db, localAt)), "带尾缀行同刻（>）多含——尾缀形态既定行为")
}

// TestTimeArgSQLiteFormatsLocalText sqlite 形态：参数格式化成与落盘一致的
// 本地偏移文本（返回 string，两侧同构可比）。
func TestTimeArgSQLiteFormatsLocalText(t *testing.T) {
	db := newProbeDB(t)

	ts := time.Date(2026, 12, 21, 8, 30, 5, 123456789, time.UTC)
	got := database.TimeArg(db, ts)
	s, ok := got.(string)
	require.True(t, ok, "sqlite 形态应返回 string，实际 %T", got)
	assert.Equal(t, ts.In(time.Local).Format(sqliteTimeLayout), s)
}

// TestTimeArgPostgreSQLPassesThrough PG 形态：参数原样透传（仍传 time.Time，
// 驱动按时间类型比较，偏移无碍）。方言门控照 pgTestDB（未配 PG_TEST_DSN 即 skip）。
func TestTimeArgPostgreSQLPassesThrough(t *testing.T) {
	db := pgTestDB(t)

	ts := time.Date(2026, 12, 21, 8, 30, 5, 123456789, time.UTC)
	assert.Equal(t, ts, database.TimeArg(db, ts), "PG 形态参数应原样透传 time.Time")
}
