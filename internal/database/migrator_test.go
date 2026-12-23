package database

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gomooth/framework/dbutil/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"server-api/internal/registry"
)

// openMigratorTestDB 打开 sqlite 文件库（账本与迁移本体同库的形态；同一路径可开
// 多个句柄、各持独立连接池——认领竞争用例的双执行者形态）。WAL + busy_timeout：
// 并发读写靠文件锁排队，而非立即报 database is locked。
func openMigratorTestDB(t *testing.T, path string) *gorm.DB {
	t.Helper()
	return openMigratorTestDBWithLogger(t, path, gormlogger.Default.LogMode(gormlogger.Silent))
}

// openMigratorTestDBWithLogger 打开 sqlite 文件库并以指定 gorm 日志器静音/观测
// SQL（DSN 同 openMigratorTestDB）。
func openMigratorTestDBWithLogger(t *testing.T, path string, logger gormlogger.Interface) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+path+"?_busy_timeout=5000&_journal_mode=WAL"), &gorm.Config{
		Logger: logger,
	})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

// discardLogger 丢弃迁移日志（日志契约在断言日志的用例里以捕获 handler 单独验证）。
func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// recordRow schema_migrations 记录行（断言用：表结构以字面列名读，不经生产模型——
// 模型漂移时此处才红）。
type recordRow struct {
	Name      string
	AppliedAt time.Time
	Checksum  string
}

// recordedRows 读 schema_migrations 全部记录（按名排序）。
func recordedRows(t *testing.T, db *gorm.DB) []recordRow {
	t.Helper()
	var rows []recordRow
	require.NoError(t, db.Table("schema_migrations").Order("name").Find(&rows).Error)
	return rows
}

// logLinesWith 取 TextHandler 日志里含 substr 的行：把断言钉在特定级别的行上——
// 同段其它级别的行可能带同样的键值（INFO 的「migration applied」也带 name=迁移名），
// 整段 Contains 会被它满足而漏掉告警本身丢字段。
func logLinesWith(logs, substr string) []string {
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		if strings.Contains(line, substr) {
			lines = append(lines, line)
		}
	}
	return lines
}

// ledgerReadLogger 冒充 gorm 日志器（其余日志静默）：账本查询（appliedSet 读
// name/checksum 两列的 SELECT ... FROM schema_migrations）执行完即经 read 发一次
// 信号。认领撞名用例据此确定执行者乙「已读过账本」的时点，再放行甲提交。
type ledgerReadLogger struct {
	gormlogger.Interface
	read chan struct{}
	once sync.Once
}

func (l *ledgerReadLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	if sql, _ := fc(); strings.Contains(sql, "FROM `schema_migrations`") && strings.Contains(sql, "`checksum`") {
		l.once.Do(func() { close(l.read) })
	}
	l.Interface.Trace(ctx, begin, fc, err)
}

// TestMigratorRunAppliesOnceAndSkipsOnRerun 首跑应用一次并留痕、重跑按账本跳过：
// 首跑 applied 为该迁移名、Up 执行 1 次、账本 1 行；重跑 applied 为空、Up 计数
// 仍为 1、账本仍 1 行。日志器传 nil 时回落 slog.Default()（本例换入捕获 handler）。
func TestMigratorRunAppliesOnceAndSkipsOnRerun(t *testing.T) {
	db := openMigratorTestDB(t, filepath.Join(t.TempDir(), "m.db"))
	ctx := context.Background()

	var logs bytes.Buffer
	// 进程级 slog.Default 交换与断言计数（==1）不可并行化——本包各用例保持顺序执行
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	var calls int32
	countingUp := func(context.Context, *gorm.DB) error {
		atomic.AddInt32(&calls, 1)
		return nil
	}
	migrations := []registry.Migration{{Name: "0001_x", Up: countingUp}}

	applied, err := NewMigrator(db, nil).Run(ctx, db, migrations)
	require.NoError(t, err)
	assert.Equal(t, []string{"0001_x"}, applied, "首跑应用该迁移")
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls), "首跑 Up 执行一次")
	rows := recordedRows(t, db)
	require.Len(t, rows, 1, "首跑后账本 1 行")
	assert.Equal(t, "0001_x", rows[0].Name)
	assert.False(t, rows[0].AppliedAt.IsZero(), "applied_at 应落应用时间")
	assert.Equal(t, 1, bytes.Count(logs.Bytes(), []byte(`msg="migration applied"`)), "应用恰记一行日志")

	applied, err = NewMigrator(db, nil).Run(ctx, db, migrations)
	require.NoError(t, err)
	assert.Empty(t, applied, "重跑按账本跳过")
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls), "重跑不再执行 Up")
	assert.Len(t, recordedRows(t, db), 1, "重跑不重复入表")
}

// TestMigratorRunSkippedLeavesNoRecordAndReparticipates 跳过哨兵不留痕且可重新
// 参与：Up 返回（包裹）ErrMigrationSkipped → Run 不报错、applied 为空、账本 0 行；
// 把 Up 改为正常返回再跑 → 该迁移被应用、Up 计数 1、账本 1 行。
func TestMigratorRunSkippedLeavesNoRecordAndReparticipates(t *testing.T) {
	db := openMigratorTestDB(t, filepath.Join(t.TempDir(), "m.db"))
	ctx := context.Background()

	var skipCalls int32
	skipping := registry.Migration{Name: "0001_x", Up: func(context.Context, *gorm.DB) error {
		atomic.AddInt32(&skipCalls, 1)
		return fmt.Errorf("gate closed: %w", ErrMigrationSkipped)
	}}

	applied, err := NewMigrator(db, discardLogger()).Run(ctx, db, []registry.Migration{skipping})
	require.NoError(t, err, "跳过不是失败")
	assert.Empty(t, applied, "跳过的迁移不计入 applied")
	assert.Empty(t, recordedRows(t, db), "跳过的迁移不得入表")
	assert.Equal(t, int32(1), atomic.LoadInt32(&skipCalls))

	// 下次执行换上「真正执行」的 Up：重新参与判定并被应用
	var calls int32
	skipping.Up = func(context.Context, *gorm.DB) error {
		atomic.AddInt32(&calls, 1)
		return nil
	}
	applied, err = NewMigrator(db, discardLogger()).Run(ctx, db, []registry.Migration{skipping})
	require.NoError(t, err)
	assert.Equal(t, []string{"0001_x"}, applied, "此前跳过的迁移在下次执行时重新参与")
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls))
	assert.Len(t, recordedRows(t, db), 1, "应用后入表")
}

// TestMigratorRunClaimedByNameSkipsUp 认领撞名即跳过 Up：两个执行者各持同一库的
// 连接、跑同名迁移——甲先认领（先记后跑：认领行在未提交的事务里、Up 挂起中），
// 乙随后 Run：乙读账本时甲的认领行尚未提交（读到「未应用」），乙的认领行写入
// 撞主键（影响 0 行）即跳过——乙的 applied 为空、Up 总计只执行 1 次、乙记
// 「applied by another runner」日志。严格先后（甲已提交后乙才读账本）的形态
// 走账本跳过，由 TestMigratorRunAppliesOnceAndSkipsOnRerun 覆盖。
func TestMigratorRunClaimedByNameSkipsUp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	first := openMigratorTestDB(t, path)
	read := make(chan struct{})
	second := openMigratorTestDBWithLogger(t, path, &ledgerReadLogger{
		Interface: gormlogger.Default.LogMode(gormlogger.Silent),
		read:      read,
	})
	ctx := context.Background()

	inUp := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseFirst := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseFirst)

	var calls int32
	migrations := []registry.Migration{{Name: "0001_x", Up: func(context.Context, *gorm.DB) error {
		atomic.AddInt32(&calls, 1)
		close(inUp) // 甲已认领，停在 Up 中
		<-release
		return nil
	}}}

	type result struct {
		applied []string
		err     error
	}
	run := func(db *gorm.DB, log *slog.Logger) <-chan result {
		done := make(chan result, 1)
		go func() {
			applied, err := NewMigrator(db, log).Run(ctx, db, migrations)
			done <- result{applied: applied, err: err}
		}()
		return done
	}

	firstDone := run(first, discardLogger())
	select {
	case <-inUp:
	case <-time.After(10 * time.Second):
		t.Fatal("甲未进入 Up")
	}

	var secondLogs bytes.Buffer
	secondDone := run(second, slog.New(slog.NewTextHandler(&secondLogs, nil)))
	select {
	case <-read: // 乙已读账本（甲的认领行未提交：读到「未应用」）
	case <-time.After(10 * time.Second):
		t.Fatal("乙未在预期时间内读到账本")
	}
	releaseFirst() // 放行甲提交认领行：乙随后的认领写入撞主键

	firstRes, secondRes := <-firstDone, <-secondDone
	require.NoError(t, firstRes.err)
	require.NoError(t, secondRes.err)
	assert.Equal(t, []string{"0001_x"}, firstRes.applied, "甲正常应用")
	assert.Empty(t, secondRes.applied, "乙的认领撞名：跳过")
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls), "Up 总计只执行一次")
	assert.Contains(t, secondLogs.String(), "applied by another runner", "乙应记认领撞名日志")
	assert.Len(t, recordedRows(t, first), 1, "账本恰 1 行")
}

// TestMigratorRunChecksumMismatchFails 账本 checksum 与代码不等即报错：同名迁移
// 首跑以 Checksum "0.5.6" 应用；再以 "0.5.7" Run → 报错（errors.Is
// ErrMigrationChecksumMismatch，文案含迁移名）、Up 不重跑、账本 checksum 不变。
func TestMigratorRunChecksumMismatchFails(t *testing.T) {
	db := openMigratorTestDB(t, filepath.Join(t.TempDir(), "m.db"))
	ctx := context.Background()

	var calls int32
	countingUp := func(context.Context, *gorm.DB) error {
		atomic.AddInt32(&calls, 1)
		return nil
	}
	migrations := []registry.Migration{{Name: "0001_x", Up: countingUp, Checksum: "0.5.6"}}

	_, err := NewMigrator(db, discardLogger()).Run(ctx, db, migrations)
	require.NoError(t, err)

	migrations[0].Checksum = "0.5.7"
	applied, err := NewMigrator(db, discardLogger()).Run(ctx, db, migrations)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrMigrationChecksumMismatch)
	assert.Contains(t, err.Error(), "0001_x", "文案含迁移名")
	assert.Empty(t, applied)
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls), "不等即中止，不得重跑")
	rows := recordedRows(t, db)
	require.Len(t, rows, 1)
	assert.Equal(t, "0.5.6", rows[0].Checksum, "账本 checksum 不被改写")
}

// TestMigratorRunChecksumEmptyCompatible 任一侧 checksum 为空即兼容：账本已记
// "0.5.6" 而代码为空、或账本为空而代码为 "0.5.6"——均无错、按账本跳过。
func TestMigratorRunChecksumEmptyCompatible(t *testing.T) {
	cases := []struct {
		name, recorded, code string
	}{
		{name: "账本有值代码为空", recorded: "0.5.6", code: ""},
		{name: "账本为空代码有值", recorded: "", code: "0.5.6"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			db := openMigratorTestDB(t, filepath.Join(t.TempDir(), "m.db"))
			ctx := context.Background()

			var calls int32
			countingUp := func(context.Context, *gorm.DB) error {
				atomic.AddInt32(&calls, 1)
				return nil
			}
			_, err := NewMigrator(db, discardLogger()).Run(ctx, db, []registry.Migration{{Name: "0001_x", Up: countingUp, Checksum: c.recorded}})
			require.NoError(t, err)
			require.Equal(t, int32(1), atomic.LoadInt32(&calls))

			applied, err := NewMigrator(db, discardLogger()).Run(ctx, db, []registry.Migration{{Name: "0001_x", Up: countingUp, Checksum: c.code}})
			require.NoError(t, err, "任一侧为空视为兼容")
			assert.Empty(t, applied, "按账本跳过")
			assert.Equal(t, int32(1), atomic.LoadInt32(&calls), "不重跑")
			rows := recordedRows(t, db)
			require.Len(t, rows, 1)
			assert.Equal(t, c.recorded, rows[0].Checksum, "账本 checksum 保持首跑值")
		})
	}
}

// TestMigratorRunLegacyLedgerGainsChecksumColumn 旧账本自动补 checksum 列：账本表
// 按引入 checksum 之前的结构手工建表（无 checksum 列）并记一行 → Run 后表得
// checksum 列（HasColumn 为真）、旧记录 checksum 为空、迁移按账本跳过。
func TestMigratorRunLegacyLedgerGainsChecksumColumn(t *testing.T) {
	db := openMigratorTestDB(t, filepath.Join(t.TempDir(), "m.db"))
	ctx := context.Background()

	require.NoError(t, db.Exec("CREATE TABLE schema_migrations (name varchar(191) PRIMARY KEY, applied_at timestamp NOT NULL)").Error)
	require.NoError(t, db.Exec("INSERT INTO schema_migrations (name, applied_at) VALUES (?, ?)", "0001_x", time.Now()).Error)

	var calls int32
	countingUp := func(context.Context, *gorm.DB) error {
		atomic.AddInt32(&calls, 1)
		return nil
	}
	applied, err := NewMigrator(db, discardLogger()).Run(ctx, db, []registry.Migration{{Name: "0001_x", Up: countingUp, Checksum: "0.5.6"}})
	require.NoError(t, err)

	assert.True(t, db.Migrator().HasColumn(&schemaMigration{}, "Checksum"), "旧账本应补上 checksum 列")
	assert.Empty(t, applied, "旧记录按账本跳过")
	assert.Equal(t, int32(0), atomic.LoadInt32(&calls), "Up 不执行")
	rows := recordedRows(t, db)
	require.Len(t, rows, 1, "旧记录保留")
	assert.Equal(t, "0001_x", rows[0].Name)
	assert.Empty(t, rows[0].Checksum, "旧记录 checksum 为空（与代码的 0.5.6 兼容）")
}

// TestMigratorRunRejectsInvalidMigration 非法入参在触库前拒绝：空名、缺 Up、缺
// 记录连接、缺目标连接——均报错、Up 未调用、库内不留痕。
func TestMigratorRunRejectsInvalidMigration(t *testing.T) {
	db := openMigratorTestDB(t, filepath.Join(t.TempDir(), "m.db"))
	ctx := context.Background()

	var calls int32
	countingUp := func(context.Context, *gorm.DB) error {
		atomic.AddInt32(&calls, 1)
		return nil
	}

	_, err := NewMigrator(db, discardLogger()).Run(ctx, db, []registry.Migration{{Name: "0001_x", Up: countingUp}, {Name: ""}})
	assert.Error(t, err, "空名迁移应拒绝")
	_, err = NewMigrator(db, discardLogger()).Run(ctx, db, []registry.Migration{{Name: "0001_x", Up: countingUp}, {Name: "0002_y"}})
	assert.Error(t, err, "缺 Up 的迁移应拒绝")
	_, err = NewMigrator(nil, discardLogger()).Run(ctx, db, nil)
	assert.Error(t, err, "缺记录连接应拒绝")
	_, err = NewMigrator(db, discardLogger()).Run(ctx, nil, nil)
	assert.Error(t, err, "缺目标连接应拒绝")

	assert.Equal(t, int32(0), atomic.LoadInt32(&calls), "非法入参不得触发任何 Up")
	assert.False(t, db.Migrator().HasTable("schema_migrations"), "非法入参不得留下任何库内痕迹")
}

// TestMigratorRunCrossDatabaseSinglePoolFallsBackToRunThenRecord 跨库 + 目标单连接
// 池：记录库与目标库是两个 sqlite 文件、目标池 max_open=1——不共享事务，Up 在
// target 自己的事务里先行提交、认领行随后提交（Up 执行期从记录库另一条连接读
// 不到认领行）；执行器对目标池容不下两条连接记告警（文案含 max_open）而不卡死：
// applied 含该名、Up 计数 1、账本 1 行。
func TestMigratorRunCrossDatabaseSinglePoolFallsBackToRunThenRecord(t *testing.T) {
	recordDB := openMigratorTestDB(t, filepath.Join(t.TempDir(), "record.db"))
	target := openMigratorTestDB(t, filepath.Join(t.TempDir(), "target.db"))
	targetSQL, err := target.DB()
	require.NoError(t, err)
	targetSQL.SetMaxOpenConns(1)
	ctx := context.Background()

	var calls int32
	var visibleDuringUp int64 = -1
	migrations := []registry.Migration{{Name: "0001_x", Up: func(_ context.Context, _ *gorm.DB) error {
		atomic.AddInt32(&calls, 1)
		// Up 执行期认领行尚未提交：从记录库另一条连接读不到
		return recordDB.Table("schema_migrations").Where("name = ?", "0001_x").Count(&visibleDuringUp).Error
	}}}

	var logs bytes.Buffer
	applied, err := NewMigrator(recordDB, slog.New(slog.NewTextHandler(&logs, nil))).Run(ctx, target, migrations)
	require.NoError(t, err)

	assert.Equal(t, []string{"0001_x"}, applied)
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls))
	assert.Len(t, recordedRows(t, recordDB), 1, "账本 1 行")
	assert.Zero(t, visibleDuringUp, "Up 执行期认领行未提交（先跑后记）")
	// 钉在告警行上：INFO 的「migration applied」行同样带 name=迁移名，整段 Contains 会被它满足
	warns := logLinesWith(logs.String(), "level=WARN")
	require.Len(t, warns, 1, "目标单连接池恰记一条告警")
	assert.Contains(t, warns[0], "max_open")
	assert.Contains(t, warns[0], "name=0001_x", "告警以结构化键 name 带迁移名")
}

// TestMigratorRunCrossDatabaseSinglePoolDegradedClaimConflictSkips 退化路径的
// 「先跑后记」撞名不报错：跨库 + 目标单连接池，Up 执行期间另一执行者已应用并写入
// 同名记录行（由 Up 内经记录库另一连接写入来模拟——退化路径不预认领，记录库上
// 没有本执行者的写锁挡着，这次写入才能成功；若仍预认领，它会撞上本执行者自己
// 的写锁直到 busy 超时）→ Up 之后的记录写入撞主键：Run 无错、applied 不含该名、
// Up 执行 1 次、记「applied by another runner」、账本恰 1 行且是先到者的记录。
func TestMigratorRunCrossDatabaseSinglePoolDegradedClaimConflictSkips(t *testing.T) {
	recordDB := openMigratorTestDB(t, filepath.Join(t.TempDir(), "record.db"))
	target := openMigratorTestDB(t, filepath.Join(t.TempDir(), "target.db"))
	targetSQL, err := target.DB()
	require.NoError(t, err)
	targetSQL.SetMaxOpenConns(1)
	ctx := context.Background()

	var calls int32
	migrations := []registry.Migration{{Name: "0001_x", Up: func(_ context.Context, _ *gorm.DB) error {
		atomic.AddInt32(&calls, 1)
		// 模拟另一执行者：本执行者的 Up 在跑时，它已应用并写入同名记录行
		return recordDB.Exec("INSERT INTO schema_migrations (name, applied_at, checksum) VALUES (?, ?, ?)",
			"0001_x", time.Now(), "0.5.6").Error
	}}}

	var logs bytes.Buffer
	applied, err := NewMigrator(recordDB, slog.New(slog.NewTextHandler(&logs, nil))).Run(ctx, target, migrations)
	require.NoError(t, err, "记录撞名不是错误")
	assert.Empty(t, applied, "另一执行者已应用并记录：不计入 applied")
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls), "退化路径不预认领，Up 照常执行一次")
	assert.Contains(t, logs.String(), "applied by another runner")
	assert.Contains(t, logs.String(), "max_open", "单连接池告警仍在")
	assert.NotContains(t, logs.String(), `msg="migration applied"`, "撞名不得记为已应用")
	rows := recordedRows(t, recordDB)
	require.Len(t, rows, 1, "账本恰 1 行（先到者写入的）")
	assert.Equal(t, "0001_x", rows[0].Name)
	assert.Equal(t, "0.5.6", rows[0].Checksum, "先到者的记录不被覆盖")
}

// TestMigratorRunWithLockOnSqlitePassesThrough 非 PG 直通：WithLock 不加锁、不触库，
// fn 直接执行且其错误原样返回；fn 为 nil、记录连接为 nil 报错。
func TestMigratorRunWithLockOnSqlitePassesThrough(t *testing.T) {
	db := openMigratorTestDB(t, filepath.Join(t.TempDir(), "m.db"))
	ctx := context.Background()

	var calls int32
	boom := errors.New("boom")
	err := NewMigrator(db, discardLogger()).WithLock(ctx, func() error {
		atomic.AddInt32(&calls, 1)
		return boom
	})
	assert.Same(t, boom, err, "fn 的错误原样返回")
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls), "fn 直接执行")
	require.NoError(t, NewMigrator(db, discardLogger()).WithLock(ctx, func() error { return nil }), "fn 无错即无错")
	assert.False(t, db.Migrator().HasTable("schema_migrations"), "直通不触库")

	assert.Error(t, NewMigrator(db, discardLogger()).WithLock(ctx, nil), "nil fn 应报错")
	assert.Error(t, NewMigrator(nil, discardLogger()).WithLock(ctx, func() error { return nil }), "nil 记录连接应报错")
}

// TestLockWait 取锁未得后的等待判定（纯函数）：等待额度内返回下一次重试前的
// 等待时长（不超过剩余额度）；额度耗尽返回 ErrMigrationLockWaitTimeout；调用方
// ctx 已结束时返回其 ctx 错误（不把「被取消」误报成「等待超时」）。
func TestLockWait(t *testing.T) {
	limit := 60 * time.Second

	t.Run("额度内按重试间隔等待", func(t *testing.T) {
		wait, err := lockWait(0, limit, nil)
		require.NoError(t, err)
		assert.Equal(t, advisoryLockRetryInterval, wait)
	})

	t.Run("剩余额度不足一个重试间隔时只等剩余", func(t *testing.T) {
		remaining := advisoryLockRetryInterval / 3
		wait, err := lockWait(limit-remaining, limit, nil)
		require.NoError(t, err)
		assert.Equal(t, remaining, wait, "末轮等待不得超出等待上限")
	})

	t.Run("额度耗尽即超时", func(t *testing.T) {
		for _, elapsed := range []time.Duration{limit, limit + time.Millisecond} {
			wait, err := lockWait(elapsed, limit, nil)
			assert.ErrorIs(t, err, ErrMigrationLockWaitTimeout, "elapsed=%v", elapsed)
			assert.Zero(t, wait, "超时后不再等待")
		}
	})

	t.Run("ctx 已结束返回其错误", func(t *testing.T) {
		canceled, cancel := context.WithCancel(context.Background())
		cancel()
		wait, err := lockWait(0, limit, canceled.Err())
		assert.ErrorIs(t, err, context.Canceled)
		assert.NotErrorIs(t, err, ErrMigrationLockWaitTimeout, "被取消不是等待超时")
		assert.Zero(t, wait)
	})
}

// TestPoolAllows 连接池容量判定：max_open 为 0（不限）或 ≥ n 为真；1 容不下 2 为
// 假；派生句柄按同池判定；nil 句柄无从判定，为假。
func TestPoolAllows(t *testing.T) {
	db := openMigratorTestDB(t, filepath.Join(t.TempDir(), "m.db"))
	sqlDB, err := db.DB()
	require.NoError(t, err)

	assert.True(t, poolAllows(db, 2), "缺省不限连接数（0）")
	assert.True(t, poolAllows(db.WithContext(context.Background()), 2), "派生句柄同池")

	sqlDB.SetMaxOpenConns(1)
	assert.False(t, poolAllows(db, 2), "单连接池容不下 2")
	assert.True(t, poolAllows(db, 1), "单连接池容得下 1")

	sqlDB.SetMaxOpenConns(2)
	assert.True(t, poolAllows(db, 2), "恰好 2")
	sqlDB.SetMaxOpenConns(5)
	assert.True(t, poolAllows(db, 2), "多于 2")

	assert.False(t, poolAllows(nil, 2), "nil 句柄按不容纳处理")
}

// blockingExecPool 挂起到 ctx 结束的假连接池（解锁超时路径专用）：gorm 的
// Exec 内部会走 Rows()/QueryContext，四个方法一律阻塞到 ctx.Done。
type blockingExecPool struct{}

func (p *blockingExecPool) ExecContext(ctx context.Context, _ string, _ ...interface{}) (sql.Result, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (p *blockingExecPool) QueryContext(ctx context.Context, _ string, _ ...interface{}) (*sql.Rows, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (p *blockingExecPool) QueryRowContext(ctx context.Context, _ string, _ ...interface{}) *sql.Row {
	<-ctx.Done()
	return nil
}

func (p *blockingExecPool) PrepareContext(ctx context.Context, _ string) (*sql.Stmt, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// TestMigratorUnlockTimeoutDiscardsOnBlackHole 解锁网络黑洞兜底：解锁不随
// 调用方 ctx 取消（锁必须释放），但须有超时上限——挂死的解锁会把启动/关闭
// 一并挂死。超时（或失败）丢弃连接：会话随连接关闭结束，会话级锁随之消亡。
func TestMigratorUnlockTimeoutDiscardsOnBlackHole(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/unlock.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec("SELECT 1").Error) // 初始化 Statement
	db.Statement.ConnPool = &blockingExecPool{}

	m := NewMigrator(db, discardLogger())
	m.unlockTimeout = 100 * time.Millisecond

	done := make(chan error, 1)
	go func() { done <- m.unlock(context.Background(), db) }()
	select {
	case <-time.After(3 * time.Second):
		t.Fatal("unlock 未在超时上限后返回（网络黑洞挂死未兜底）")
	case err := <-done:
		require.Error(t, err, "超时路径应丢弃连接并返回错误")
		assert.ErrorContains(t, err, "not a dedicated connection", "假池非固定连接，丢弃路径返回说明性错误")
	}
}
