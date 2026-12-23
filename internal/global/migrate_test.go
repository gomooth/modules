// MigrateData 双轨迁移链路测试：具名版本化迁移先行（按目标连接分组、全部
// 连接先于任何执行解析），无名基线闭包随后于迁移锁下串行；门控不变。
// 不读配置文件：配置经 config.Swap 换入内存态；具名执行器与基线加锁器换成
// 记录调用序的替身（包级注入位），platform 连接按需注册独占的 sqlite 文件库。

package global

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/gomooth/framework/dbutil/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"server-api/internal/config"
	"server-api/internal/database"
	"server-api/internal/registry"
)

// swapMigrateConfig 换入内存态迁移配置（Enabled/AutoMigrate 取入参）并复位：
// 配置指针、日志、registry 登记态三者在用例结束后原样归还。
func swapMigrateConfig(t *testing.T, enabled, autoMigrate bool) {
	t.Helper()
	t.Cleanup(registry.ResetForTest)

	origCfg := config.Current()
	t.Cleanup(func() { config.Swap(origCfg) })

	origLog := Log
	t.Cleanup(func() { Log = origLog })
	Log = slog.New(slog.NewTextHandler(io.Discard, nil))

	cnf := *origCfg
	cnf.Data.Persistent.Enabled = enabled
	cnf.Data.Persistent.AutoMigrate = autoMigrate
	config.Swap(&cnf)
}

// openMigrateDB 打开独占的 sqlite 文件库充当一个连接（用例结束关闭）。
func openMigrateDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "migrate.db")+"?_busy_timeout=5000&_journal_mode=WAL"), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

// registerMigrateDB 注册一个独占的 sqlite 文件库为具名连接（用例结束注销）。
func registerMigrateDB(t *testing.T, name string) *gorm.DB {
	t.Helper()
	db := openMigrateDB(t)
	require.NoError(t, database.Register(name, db))
	t.Cleanup(func() { _ = database.Unregister(name) })
	return db
}

// ensureMigratePlatform 取 platform 连接：已注册则复用；未注册则注册独占的
// sqlite 文件库（不经 InitDataBase，用例结束注销）。
func ensureMigratePlatform(t *testing.T) *gorm.DB {
	t.Helper()
	if db, err := database.Get("platform"); err == nil {
		return db
	}
	return registerMigrateDB(t, "platform")
}

// versionedRunCall 一次 Run 调用的记录（目标连接 + 迁移名，按传入顺序）。
type versionedRunCall struct {
	target *gorm.DB
	names  []string
}

// recordingVersionedMigrator Run 替身：记录每次调用的目标连接与迁移名；
// onRun 在每次 Run 进入时触发（用例据此记录具名迁移与基线闭包的先后）。
type recordingVersionedMigrator struct {
	calls []versionedRunCall
	onRun func()
}

func (m *recordingVersionedMigrator) Run(_ context.Context, target *gorm.DB, migrations []registry.Migration) ([]string, error) {
	call := versionedRunCall{target: target}
	for _, mig := range migrations {
		call.names = append(call.names, mig.Name)
	}
	m.calls = append(m.calls, call)
	if m.onRun != nil {
		m.onRun()
	}
	return call.names, nil
}

// useRecordingVersionedMigrator 把具名迁移执行器换成记录调用的替身（用例结束还原）。
func useRecordingVersionedMigrator(t *testing.T) *recordingVersionedMigrator {
	t.Helper()
	fake := &recordingVersionedMigrator{}
	origNew := newVersionedMigrator
	t.Cleanup(func() { newVersionedMigrator = origNew })
	newVersionedMigrator = func(*gorm.DB) versionedMigrator { return fake }
	return fake
}

// recordingLocker WithLock 替身：记录取锁次数与闭包执行时的锁深度；onLock 在
// 进入 WithLock（闭包执行前）时触发（用例据此记录锁与闭包的先后）。
type recordingLocker struct {
	calls  int
	depth  int
	onLock func()
}

func (l *recordingLocker) WithLock(_ context.Context, fn func() error) error {
	l.calls++
	if l.onLock != nil {
		l.onLock()
	}
	l.depth++
	defer func() { l.depth-- }()
	return fn()
}

// useRecordingLocker 把无名基线闭包的加锁执行器换成记录调用的替身（用例结束还原）。
func useRecordingLocker(t *testing.T) *recordingLocker {
	t.Helper()
	fake := &recordingLocker{}
	origNew := newBaselineLocker
	t.Cleanup(func() { newBaselineLocker = origNew })
	newBaselineLocker = func(*gorm.DB) baselineLocker { return fake }
	return fake
}

// assertSamePool 断言句柄与指定连接同池（同一 *sql.DB）：替身收到的即登记句柄
// 本身；真实执行器在事务内执行、收到的是事务句柄，故按连接池比较（gorm 自
// 事务句柄回溯到其 *sql.DB）。布尔比较而非 assert.Same：失败输出不倾倒整个
// *sql.DB 内部状态。
func assertSamePool(t *testing.T, want, got *gorm.DB, msg string) {
	t.Helper()
	require.NotNil(t, got, "目标句柄未被记录（Run 未被调用）")
	wantDB, err := want.DB()
	require.NoError(t, err)
	gotDB, err := got.DB()
	require.NoError(t, err)
	assert.True(t, wantDB == gotDB, "%s（收到的连接与期望不属于同一连接池）", msg)
}

// TestMigrateDataRunsVersionedBeforeBaselines 双轨顺序：具名版本化迁移先于
// 无名基线闭包；具名迁移在其 DBConnect 求得的连接（platform）上执行。
func TestMigrateDataRunsVersionedBeforeBaselines(t *testing.T) {
	swapMigrateConfig(t, true, true)
	platform := ensureMigratePlatform(t)
	fake := useRecordingVersionedMigrator(t)
	useRecordingLocker(t)

	var order []string
	fake.onRun = func() { order = append(order, "versioned") }
	require.NoError(t, registry.RegisterMigrationVersioned(registry.Migration{
		Name:      "0001_test_order_probe",
		DBConnect: func() string { return "platform" },
		Up:        func(context.Context, *gorm.DB) error { return nil },
	}))
	registry.RegisterMigration(func(context.Context) error {
		order = append(order, "baseline")
		return nil
	})

	require.NoError(t, MigrateData())

	assert.Equal(t, []string{"versioned", "baseline"}, order, "具名迁移先行，无名基线闭包随后")
	require.Len(t, fake.calls, 1, "具名迁移应执行一轮 Run")
	assertSamePool(t, platform, fake.calls[0].target, "替身应收到 DBConnect 求得的 platform 连接")
	assert.Equal(t, []string{"0001_test_order_probe"}, fake.calls[0].names, "登记的具名迁移应传给执行器")
}

// TestMigrateDataResolvesAllConnectsBeforeRunning 全部连接先于任何迁移执行
// 解析：任一迁移的目标连接取不到即报错（点名迁移与连接），不留下部分应用的
// 库——替身 Run 未被调用、基线闭包未执行、未取锁。
func TestMigrateDataResolvesAllConnectsBeforeRunning(t *testing.T) {
	swapMigrateConfig(t, true, true)
	ensureMigratePlatform(t)
	fake := useRecordingVersionedMigrator(t)
	locker := useRecordingLocker(t)

	var baselineCalls int
	require.NoError(t, registry.RegisterMigrationVersioned(registry.Migration{
		Name: "0001_test_resolve_ok",
		Up:   func(context.Context, *gorm.DB) error { return nil },
	}))
	require.NoError(t, registry.RegisterMigrationVersioned(registry.Migration{
		Name:      "0002_test_resolve_ghost",
		DBConnect: func() string { return "ghost" },
		Up:        func(context.Context, *gorm.DB) error { return nil },
	}))
	registry.RegisterMigration(func(context.Context) error {
		baselineCalls++
		return nil
	})

	err := MigrateData()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "migration 0002", "错误应点名取不到连接的迁移")
	assert.Contains(t, err.Error(), "ghost", "错误应点名取不到的连接名")
	assert.Empty(t, fake.calls, "连接解析失败时不得执行任何迁移")
	assert.Zero(t, locker.calls, "连接解析失败时不得取锁")
	assert.Zero(t, baselineCalls, "连接解析失败时不得执行基线闭包")
}

// TestMigrateDataBaselinesRunUnderLock 无名基线闭包在加锁执行器的 WithLock 内
// 执行：与具名迁移同一把迁移锁串行化（多进程同时首启不在建表上竞争）。
func TestMigrateDataBaselinesRunUnderLock(t *testing.T) {
	swapMigrateConfig(t, true, true)
	ensureMigratePlatform(t)
	useRecordingVersionedMigrator(t)
	locker := useRecordingLocker(t)

	var order []string
	locker.onLock = func() { order = append(order, "lock") }
	registry.RegisterMigration(func(context.Context) error {
		order = append(order, "fn")
		return nil
	})

	require.NoError(t, MigrateData())

	assert.Equal(t, []string{"lock", "fn"}, order, "基线闭包应整体处于 WithLock 内执行")
	assert.Equal(t, 1, locker.calls, "全部闭包作为整体取锁恰一次")
	assert.Zero(t, locker.depth, "WithLock 返回后不应仍处于锁内")
}

// TestMigrateDataGateUnchanged 门控不变：auto_migrate 关闭或持久化未启用时
// MigrateData 直接返回——具名迁移与基线闭包都不执行、不取锁。
func TestMigrateDataGateUnchanged(t *testing.T) {
	t.Run("auto_migrate_disabled", func(t *testing.T) {
		swapMigrateConfig(t, true, false)
		assertGateZeroCalls(t)
	})
	t.Run("persistent_disabled", func(t *testing.T) {
		swapMigrateConfig(t, false, true)
		assertGateZeroCalls(t)
	})
}

// assertGateZeroCalls 登记具名与基线探针后执行 MigrateData，断言替身零调用。
func assertGateZeroCalls(t *testing.T) {
	t.Helper()
	fake := useRecordingVersionedMigrator(t)
	locker := useRecordingLocker(t)

	var baselineCalls int
	require.NoError(t, registry.RegisterMigrationVersioned(registry.Migration{
		Name: "0001_test_gate_probe",
		Up:   func(context.Context, *gorm.DB) error { return nil },
	}))
	registry.RegisterMigration(func(context.Context) error {
		baselineCalls++
		return nil
	})

	require.NoError(t, MigrateData())
	assert.Empty(t, fake.calls, "门控关闭时具名迁移不应执行")
	assert.Zero(t, locker.calls, "门控关闭时不应取锁")
	assert.Zero(t, baselineCalls, "门控关闭时基线闭包不应执行")
}
