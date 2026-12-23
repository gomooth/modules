package database

import (
	"bytes"
	"context"
	"database/sql/driver"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gomooth/framework/dbutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"server-api/internal/config"
	"server-api/internal/registry"
)

// pgTestDSN 取 PG 门控用例的连接串，兼作门控：testing.Short 或方言未开启即跳过
// （文案带变量名，-v 可见为何没跑）。开启判定以测试配置声明的驱动为准——声明
// postgres 即开启，不按连通性探测；环境变量 PG_TEST_DSN 显式注入亦视同开启，
// 且连接串优先取环境串（CI 与本地临时库经它注入），无环境串时回退配置声明串。
// 本包内部测试（package database）看不到外部测试包 database_test 的 pgTestDB
// （migrate_pg_test.go），也不能 import testhelper（它 import 本包，成环）——
// 门控经 config.TestConfigDrivers 判定，主文件路径在本测试内解析：
// TEST_CONFIG_PATH 非空用之，否则相对包目录的 ../../storage/config/config.toml
// （go test 的 cwd 为包目录）；配置缺失/不可读视同无配置，只认 PG_TEST_DSN。
// 病态配置（声明 postgres 但连接串为空）显式跳过并注明，不把空串当可用串——
// 误配置无害缺测，FAIL 反而把它升格为构建红；真连接失败仍由调用方 fail-loud
// （与 automigrate_test.go 的 mysqlTestDB 同一口径）。
func pgTestDSN(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("short mode: skip PostgreSQL migration tests")
	}
	if dsn := strings.TrimSpace(os.Getenv("PG_TEST_DSN")); dsn != "" {
		return dsn
	}
	main := pgTestMainConfigPath()
	drivers, err := config.TestConfigDrivers([]string{main})
	if err != nil || !drivers["postgres"] {
		t.Skipf("环境变量 PG_TEST_DSN 未设置且测试配置未声明 PostgreSQL 连接，跳过 PostgreSQL 用例")
	}
	// TestConfigDrivers 只回驱动集合，配置声明串回退取自同参数的完整加载结果
	loaded, err := config.Load([]string{main}, config.LoadOptions{
		StartupEnv:    config.ResolveStartupEnv("test", "", ""),
		DisableDotenv: true,
	})
	if err != nil {
		t.Skipf("读取测试配置失败，跳过 PostgreSQL 用例: %v", err)
	}
	for _, conn := range loaded.Config.Data.Persistent.Connects {
		if strings.EqualFold(strings.TrimSpace(conn.Driver), "postgres") {
			if dsn := strings.TrimSpace(conn.Dsn); dsn != "" {
				return dsn
			}
			t.Skipf("测试配置已声明 PostgreSQL 但连接串为空（检查配置），跳过 PostgreSQL 用例")
		}
	}
	t.Skipf("环境变量 PG_TEST_DSN 未设置且测试配置未声明 PostgreSQL 连接，跳过 PostgreSQL 用例")
	return ""
}

// pgTestMainConfigPath 测试配置主文件路径：TEST_CONFIG_PATH 非空用之，否则相对
// 包目录（go test 的 cwd）的项目配置；文件不存在时 TestConfigDrivers 如实报错，
// 调用侧视同无配置。
func pgTestMainConfigPath() string {
	if p := strings.TrimSpace(os.Getenv("TEST_CONFIG_PATH")); p != "" {
		return p
	}
	return "../../storage/config/config.toml"
}

// openPGTestDB 按 dsn 开一个独立的 PG 连接池（并发用例的每个执行者各持一个池：
// 咨询锁是会话级，同池连接可能复用同一会话，验证互斥须各持独立池），用例结束
// 关闭。开池方式同 pgTestDB（dbutil.Connect）；连接名带进程号与时间戳，同进程
// 复跑不撞名。
func openPGTestDB(t *testing.T, dsn, role string) *gorm.DB {
	t.Helper()
	name := fmt.Sprintf("migrator-pg-test/%s-%d-%d", role, os.Getpid(), time.Now().UnixNano())
	db, err := dbutil.Connect(&dbutil.Option{
		Name: name,
		Config: &dbutil.ConnectConfig{
			Driver: "postgres",
			Dsn:    dsn,
		},
	})
	require.NoError(t, err, "连接 PostgreSQL")
	t.Cleanup(func() { _ = dbutil.Close(name) })
	return db
}

// pgAdvisoryLockHeld 从 db 取任一连接查 pg_locks，数当前库上授予中的两键咨询锁
// （键一 advisoryLockKey、键二 schemaExpr 的哈希——通常传 current_schema()；
// current_schema() 为 NULL 的兜底用例传空串字面量 ”）。咨询锁按库隔离，以 database 列
// 限定到当前库。schemaExpr 是调用方写死的 SQL 表达式，不接外部输入。
func pgAdvisoryLockHeld(db *gorm.DB, schemaExpr string) (int64, error) {
	var held int64
	err := db.Raw("SELECT count(*) FROM pg_locks WHERE locktype = 'advisory'"+
		" AND classid = ? AND objid = hashtext("+schemaExpr+") AND objsubid = 2 AND granted"+
		" AND database = (SELECT oid FROM pg_database WHERE datname = current_database())",
		advisoryLockKey).Scan(&held).Error
	return held, err
}

// requireAdvisoryLockHeld 断言当前库上授予中的两键咨询锁（键二 = 当前 schema 的
// 哈希）恰为 want 把。只在测试 goroutine 上调用（内部 require）。
func requireAdvisoryLockHeld(t *testing.T, db *gorm.DB, want int64, msg string) {
	t.Helper()
	held, err := pgAdvisoryLockHeld(db, "current_schema()")
	require.NoError(t, err)
	require.Equal(t, want, held, msg)
}

// countingMigration 建一张表的迁移：Up 调用计入 calls，可选休眠拉长执行窗口
// （并发用例：放大「读已应用集 → 执行」的竞争区间，让其余执行者真的撞上锁）。
func countingMigration(name, table string, calls *int32, hold time.Duration) registry.Migration {
	return registry.Migration{
		Name: name,
		Up: func(_ context.Context, db *gorm.DB) error {
			atomic.AddInt32(calls, 1)
			if hold > 0 {
				time.Sleep(hold)
			}
			return db.Exec("CREATE TABLE " + table + " (id integer primary key)").Error
		},
	}
}

// pgUniqueTag 每次调用唯一的迁移名（表名由它派生）：连接串指向的可能是共享库，
// 同进程复跑亦不得撞上一轮残留的账本行。
func pgUniqueTag(prefix string) string {
	return fmt.Sprintf("%s%d", prefix, time.Now().UnixNano())
}

// TestMigratorLockKeyToleratesMissingSearchPathSchema 锁键二按当前 schema 派生，
// current_schema() 为 NULL（search_path 指向不存在的 schema）时须兜底：COALESCE
// 取空串的哈希——否则 hashtext(NULL) 为 NULL，pg_try_advisory_lock(?, NULL) 整句
// 返回 NULL，Scan 进 bool 报错，锁永远取不到。SET 只作用于执行它的那条连接：池内
// 仅此一条空闲连接，WithLock 固定连接时复用它；fn 执行期从另一条连接查 pg_locks，
// 持有的锁键二须是空串的哈希而非 public 的——复用落空（锁键按 public 派生）在此
// 报出。
func TestMigratorLockKeyToleratesMissingSearchPathSchema(t *testing.T) {
	db := openPGTestDB(t, pgTestDSN(t), "missing-schema")
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxIdleConns(2) // SET 过的连接留在池里供 WithLock 复用（不因空闲上限被关）
	require.NoError(t, db.Exec("SET search_path = 'qst_no_such_schema'").Error)

	var calls int32
	err = NewMigrator(db, discardLogger()).WithLock(context.Background(), func() error {
		atomic.AddInt32(&calls, 1)
		held, err := pgAdvisoryLockHeld(db, "''")
		require.NoError(t, err)
		assert.Equal(t, int64(1), held, "锁键二应为空串的哈希（current_schema() 为 NULL 时 COALESCE 兜底）")
		return nil
	})
	require.NoError(t, err, "current_schema() 为 NULL 时取锁仍应成功")
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls), "fn 执行一次")

	// 键二同样按空串的哈希核对（与持锁时的键一致；谓词写死 ''，不依赖查询连接的 schema）
	held, err := pgAdvisoryLockHeld(db, "''")
	require.NoError(t, err)
	assert.Zero(t, held, "WithLock 返回后锁已释放")
}

// TestMigratorWithLockSerializesOnPostgres PG 门控：WithLock 在真 PG 上取会话级
// 咨询锁——执行者甲先进入临界区并停住，持锁期间另一条连接查 pg_locks，两键形态
// 的咨询锁恰 1 把授予中（classid = 键一、objid = 当前 schema 哈希、objsubid = 2）；
// 执行者乙其间已在轮询取锁，跨两个重试间隔仍进不了临界区；放行甲后乙才进入
// （同样持锁 1 把）；双方返回后锁已释放（pg_locks 无残留：连接归还连接池后会话
// 锁不会自行消失，漏解锁会永久阻塞后到的迁移）。
func TestMigratorWithLockSerializesOnPostgres(t *testing.T) {
	dsn := pgTestDSN(t)
	runners := []*gorm.DB{
		openPGTestDB(t, dsn, "withlock-0"),
		openPGTestDB(t, dsn, "withlock-1"),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// enter 进入临界区：计入在座数并刷新峰值（fn 只执行一次，entered 关闭一次），
	// 停到 release 放行后离场
	var active, peak int32
	enter := func(entered chan<- struct{}, release <-chan struct{}) func() error {
		return func() error {
			n := atomic.AddInt32(&active, 1)
			for {
				p := atomic.LoadInt32(&peak)
				if n <= p || atomic.CompareAndSwapInt32(&peak, p, n) {
					break
				}
			}
			close(entered)
			<-release
			atomic.AddInt32(&active, -1)
			return nil
		}
	}
	entered := []chan struct{}{make(chan struct{}), make(chan struct{})}
	release := []chan struct{}{make(chan struct{}), make(chan struct{})}
	var unblockOnce [2]sync.Once
	unblock := func(i int) { unblockOnce[i].Do(func() { close(release[i]) }) }
	t.Cleanup(func() { unblock(0); unblock(1) })

	errs := make([]error, len(runners))
	var wg sync.WaitGroup
	start := func(i int) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = NewMigrator(runners[i], discardLogger()).WithLock(ctx, enter(entered[i], release[i]))
		}()
	}

	// 甲：先进入临界区，持锁停住
	start(0)
	select {
	case <-entered[0]:
	case <-time.After(10 * time.Second):
		t.Fatal("甲未进入临界区")
	}
	requireAdvisoryLockHeld(t, runners[1], 1, "甲持锁期间两键咨询锁恰 1 把授予中")

	// 乙：已在轮询取锁——甲未放行，跨两个重试间隔仍进不了临界区
	start(1)
	select {
	case <-entered[1]:
		t.Fatal("甲持锁期间乙进入了临界区：咨询锁未互斥")
	case <-time.After(2 * advisoryLockRetryInterval):
	}
	requireAdvisoryLockHeld(t, runners[1], 1, "乙的失败重试不新增锁")

	// 放行甲：乙随后取到锁进入，同样持锁 1 把
	unblock(0)
	select {
	case <-entered[1]:
	case <-time.After(10 * time.Second):
		t.Fatal("甲放行后乙未进入临界区")
	}
	requireAdvisoryLockHeld(t, runners[1], 1, "乙持锁期间两键咨询锁恰 1 把授予中")
	unblock(1)

	wg.Wait()
	for i, err := range errs {
		require.NoError(t, err, "执行者 %d", i)
	}
	assert.Equal(t, int32(1), atomic.LoadInt32(&peak), "任一时刻仅一个执行者在临界区内")
	assert.Zero(t, atomic.LoadInt32(&active), "双方均已离开临界区")
	requireAdvisoryLockHeld(t, runners[0], 0, "WithLock 返回后咨询锁应已释放")
}

// TestMigratorConcurrentRunsApplyOncePostgres PG 门控：三个执行者各持独立连接池、
// 同时跑同一组迁移。断言各方无错、applied 并集 = 迁移名集且无重复、每个迁移的 Up
// 恰执行一次、账本留痕齐全，外加咨询锁独有的形态——先取到锁的执行者做完整组，
// 后到者等锁释放后在账本里看到名字、整组跳过（只有一方的 applied 非空；无锁方言
// 的认领冲突路径可能把一组迁移拆给多个执行者）。
func TestMigratorConcurrentRunsApplyOncePostgres(t *testing.T) {
	dsn := pgTestDSN(t)
	tag := pgUniqueTag("pgcr")
	names := []string{tag + "_0001_a", tag + "_0002_b"}
	tables := []string{"t_" + tag + "_a", "t_" + tag + "_b"}

	const runnerCount = 3
	pools := make([]*gorm.DB, runnerCount)
	for i := range pools {
		pools[i] = openPGTestDB(t, dsn, fmt.Sprintf("concurrent-%d", i))
	}
	t.Cleanup(func() {
		_ = pools[0].Exec("DROP TABLE IF EXISTS " + strings.Join(tables, ", ")).Error
		_ = pools[0].Exec("DELETE FROM schema_migrations WHERE name IN ?", names).Error
	})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var calls int32
	migrations := []registry.Migration{
		countingMigration(names[0], tables[0], &calls, 150*time.Millisecond),
		countingMigration(names[1], tables[1], &calls, 150*time.Millisecond),
	}

	start := make(chan struct{})
	applied := make([][]string, runnerCount)
	errs := make([]error, runnerCount)
	var wg sync.WaitGroup
	for i, db := range pools {
		wg.Add(1)
		go func(i int, db *gorm.DB) {
			defer wg.Done()
			<-start
			applied[i], errs[i] = NewMigrator(db, discardLogger()).Run(ctx, db, migrations)
		}(i, db)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		require.NoError(t, err, "执行者 %d", i)
	}
	seen := make(map[string]bool)
	for i, list := range applied {
		for _, name := range list {
			assert.False(t, seen[name], "迁移 %s 被重复应用（执行者 %d）", name, i)
			seen[name] = true
		}
	}
	assert.Len(t, seen, len(migrations), "applied 并集 = 迁移名集")
	assert.Equal(t, int32(len(migrations)), atomic.LoadInt32(&calls), "每个迁移的 Up 恰好执行一次")
	sizes := make([]int, runnerCount)
	for i := range applied {
		sizes[i] = len(applied[i])
	}
	sort.Ints(sizes)
	assert.Equal(t, []int{0, 0, len(migrations)}, sizes, "咨询锁下整组迁移由一方一次做完，其余整组跳过")

	var recorded []string
	require.NoError(t, pools[0].Table("schema_migrations").Where("name IN ?", names).
		Order("name").Pluck("name", &recorded).Error)
	assert.Equal(t, names, recorded, "两条迁移均应留痕")
	for _, table := range tables {
		assert.True(t, pools[0].Migrator().HasTable(table), "迁移建的表 %s 应存在", table)
	}
}

// TestMigratorLockWaitTimesOutPostgres PG 门控：锁被另一条会话持有（两键形态：键一
// 常量、键二当前 schema 哈希）且超过等待上限时，Run 返回 ErrMigrationLockWaitTimeout
// （有界等待，不无限阻塞；须等满额度而非立即放弃），迁移不执行、不留痕。
func TestMigratorLockWaitTimesOutPostgres(t *testing.T) {
	dsn := pgTestDSN(t)
	holder := openPGTestDB(t, dsn, "lock-holder")
	waiter := openPGTestDB(t, dsn, "lock-waiter")

	tag := pgUniqueTag("pgwd")
	table := "t_" + tag + "_a"
	t.Cleanup(func() {
		_ = waiter.Exec("DROP TABLE IF EXISTS " + table).Error
		_ = waiter.Exec("DELETE FROM schema_migrations WHERE name = ?", tag).Error
	})

	// 另一条会话持有同一把会话级咨询锁，期间 Run 必须在缩短后的上限内放弃
	err := holder.WithContext(context.Background()).Connection(func(conn *gorm.DB) error {
		require.NoError(t, conn.Exec("SELECT pg_advisory_lock(?, hashtext(current_schema()))", advisoryLockKey).Error)
		defer func() {
			_ = conn.Exec("SELECT pg_advisory_unlock(?, hashtext(current_schema()))", advisoryLockKey).Error
		}()
		requireAdvisoryLockHeld(t, waiter, 1, "另一条会话持有两键咨询锁")

		var calls int32
		migrator := NewMigrator(waiter, discardLogger())
		migrator.lockWaitTimeout = 500 * time.Millisecond
		start := time.Now()
		applied, runErr := migrator.Run(context.Background(), waiter,
			[]registry.Migration{countingMigration(tag, table, &calls, 0)})
		elapsed := time.Since(start)

		require.ErrorIs(t, runErr, ErrMigrationLockWaitTimeout)
		assert.Contains(t, runErr.Error(), "migration lock wait timeout")
		assert.Empty(t, applied, "未取到锁不得应用任何迁移")
		assert.Zero(t, atomic.LoadInt32(&calls), "未取到锁不得执行 Up")
		assert.GreaterOrEqual(t, elapsed, migrator.lockWaitTimeout, "须等满等待额度再放弃")
		assert.Less(t, elapsed, 30*time.Second, "等待有上限，不得无限阻塞")
		assert.False(t, waiter.Migrator().HasTable(table), "未取到锁不得执行迁移")
		return nil
	})
	require.NoError(t, err)

	var recorded int64
	require.NoError(t, waiter.Table("schema_migrations").Where("name = ?", tag).Count(&recorded).Error)
	assert.Zero(t, recorded, "未取到锁不得留痕")
}

// TestMigratorUnlockFailureDiscardsConnectionPostgres PG 门控：解锁前持锁会话被终止
// （pg_terminate_backend）→ unlock 返回 driver.ErrBadConn，该连接被连接池丢弃
// （不回池复用坏连接），连接池另开新连接照常服务；会话结束即释放会话级咨询锁
// （pg_locks 无残留）。
func TestMigratorUnlockFailureDiscardsConnectionPostgres(t *testing.T) {
	dsn := pgTestDSN(t)
	db := openPGTestDB(t, dsn, "unlock-fail")
	killer := openPGTestDB(t, dsn, "unlock-killer")
	sqlDB, err := db.DB()
	require.NoError(t, err)

	var unlockErr error
	err = db.WithContext(context.Background()).Connection(func(conn *gorm.DB) error {
		require.NoError(t, conn.Exec("SELECT pg_advisory_lock(?, hashtext(current_schema()))", advisoryLockKey).Error)
		var pid int64
		require.NoError(t, conn.Raw("SELECT pg_backend_pid()").Scan(&pid).Error)
		require.NoError(t, killer.Exec("SELECT pg_terminate_backend(?)", pid).Error)

		unlockErr = NewMigrator(db, discardLogger()).unlock(context.Background(), conn)
		return nil
	})
	require.NoError(t, err)

	assert.ErrorIs(t, unlockErr, driver.ErrBadConn, "会话被终止后的解锁失败应返回 driver.ErrBadConn")
	assert.Zero(t, sqlDB.Stats().OpenConnections, "解锁失败的连接应被丢弃，而非归还连接池")

	// 连接池另开新连接照常服务；被终止的会话不再持有咨询锁
	assert.NoError(t, db.Exec("SELECT 1").Error)
	assert.Equal(t, 1, sqlDB.Stats().OpenConnections)
	requireAdvisoryLockHeld(t, db, 0, "持锁会话被丢弃后咨询锁应已释放")
}

// TestMigratorUnlockWithoutHeldLockDiscardsPostgres PG 门控：固定连接上并不持有咨询
// 锁时解锁——pg_advisory_unlock 返回 false 而非报错（语句成功 ≠ 锁已释放；成因之一：
// 迁移在固定会话上持久化 SET search_path，键二按解锁时的 schema 重算已与加锁时不同，
// 原锁仍挂在会话上）。unlock 须把 false 当作「锁未释放」处理：记 Error 日志、丢弃该
// 连接（会话结束即释放其上全部会话级锁），返回 driver.ErrBadConn；连接池另开新连接
// 照常服务。
func TestMigratorUnlockWithoutHeldLockDiscardsPostgres(t *testing.T) {
	db := openPGTestDB(t, pgTestDSN(t), "unlock-nothing")
	sqlDB, err := db.DB()
	require.NoError(t, err)

	var logs bytes.Buffer
	var unlockErr error
	err = db.WithContext(context.Background()).Connection(func(conn *gorm.DB) error {
		require.NoError(t, conn.Exec("SELECT 1").Error, "固定连接应可用")
		require.Equal(t, 1, sqlDB.Stats().OpenConnections)

		unlockErr = NewMigrator(db, slog.New(slog.NewTextHandler(&logs, nil))).unlock(context.Background(), conn)
		return nil
	})
	require.NoError(t, err)

	assert.ErrorIs(t, unlockErr, driver.ErrBadConn, "未释放任何锁时应返回 driver.ErrBadConn")
	assert.Contains(t, logs.String(), "migration advisory unlock released nothing", "应记「未释放」日志")
	assert.Contains(t, logs.String(), "level=ERROR", "应记 Error 级日志")
	assert.Zero(t, sqlDB.Stats().OpenConnections, "未释放锁的连接应被丢弃，而非归还连接池")

	// 丢弃不影响连接池继续服务：后续语句另开新连接执行
	assert.NoError(t, db.Exec("SELECT 1").Error)
	assert.Equal(t, 1, sqlDB.Stats().OpenConnections)
	requireAdvisoryLockHeld(t, db, 0, "无残留咨询锁")
}

// TestMigratorWithLockSingleConnectionPoolFallsBackOnPostgres PG 门控：记录池
// max_open=1 时 WithLock 退化为不加锁直跑——fn 在持锁连接之外另取连接，单连接池下
// 取不到会一直等到 ctx 结束（启动卡死），故宁可退化：WithLock 立即返回、fn 执行、
// 记告警（文案含 max_open），期间 pg_locks 无锁；恢复不限连接数后 WithLock 照常
// 取锁。
func TestMigratorWithLockSingleConnectionPoolFallsBackOnPostgres(t *testing.T) {
	db := openPGTestDB(t, pgTestDSN(t), "withlock-single-pool")
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.SetMaxOpenConns(-1) })

	var logs bytes.Buffer
	migrator := NewMigrator(db, slog.New(slog.NewTextHandler(&logs, nil)))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var calls int32
	start := time.Now()
	err = migrator.WithLock(ctx, func() error {
		atomic.AddInt32(&calls, 1)
		return nil
	})
	require.NoError(t, err, "单连接池应退化直跑，而非等连接直到 ctx 结束")
	assert.Less(t, time.Since(start), 5*time.Second, "应在等待上限前返回")
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls), "fn 执行")
	assert.Contains(t, logs.String(), "max_open", "退化应记告警")
	requireAdvisoryLockHeld(t, db, 0, "退化直跑不取锁")

	// 恢复不限连接数：WithLock 照常取锁（fn 执行期持锁 1 把），返回后释放
	sqlDB.SetMaxOpenConns(-1)
	var locked int32
	err = migrator.WithLock(ctx, func() error {
		atomic.AddInt32(&locked, 1)
		requireAdvisoryLockHeld(t, db, 1, "恢复连接数后 WithLock 应持锁")
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, int32(1), atomic.LoadInt32(&locked), "恢复后 fn 执行")
	requireAdvisoryLockHeld(t, db, 0, "返回后锁已释放")
}

// TestMigratorWithLockDegradedDoesNotExcludeRunOnPostgres PG 门控，钉住单连接池下
// Run 与 WithLock 的不对称：Run 固定唯一连接取锁，账本读写、认领事务与 Up 全程在
// 同一连接上，不需要第二条，照常持锁；WithLock 的 fn 在持锁连接之外另取连接，单
// 连接池下取不到会卡死启动，故退化为不加锁直跑。两者于是互不互斥——Run 持锁
// 期间 WithLock 的 fn 照常执行。这是接受的取舍（宁可退化不加锁，不可死锁），
// 前提是记录池 max_open >= 2（退化告警里提示）。
func TestMigratorWithLockDegradedDoesNotExcludeRunOnPostgres(t *testing.T) {
	dsn := pgTestDSN(t)
	runner := openPGTestDB(t, dsn, "single-pool-run")
	observer := openPGTestDB(t, dsn, "single-pool-observer")
	sqlDB, err := runner.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.SetMaxOpenConns(-1) })

	tag := pgUniqueTag("pgdr")
	table := "t_" + tag + "_a"
	t.Cleanup(func() {
		_ = observer.Exec("DROP TABLE IF EXISTS " + table).Error
		_ = observer.Exec("DELETE FROM schema_migrations WHERE name = ?", tag).Error
	})

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	inUp := make(chan struct{})
	release := make(chan struct{})
	var unblockOnce sync.Once
	unblock := func() { unblockOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)

	// Run：持锁、认领后停在 Up 中（唯一连接被固定，池内再无空闲连接）
	type result struct {
		applied []string
		err     error
	}
	runDone := make(chan result, 1)
	go func() {
		applied, err := NewMigrator(runner, discardLogger()).Run(ctx, runner,
			[]registry.Migration{{Name: tag, Up: func(_ context.Context, tx *gorm.DB) error {
				close(inUp)
				<-release
				return tx.Exec("CREATE TABLE " + table + " (id integer primary key)").Error
			}}})
		runDone <- result{applied: applied, err: err}
	}()
	select {
	case <-inUp:
	case <-time.After(10 * time.Second):
		t.Fatal("Run 未进入 Up")
	}
	requireAdvisoryLockHeld(t, observer, 1, "单连接池不碍 Run 取咨询锁")

	// WithLock：单连接池退化为不加锁直跑——Run 持锁期间 fn 即执行
	var logs bytes.Buffer
	var calls int32
	lockCtx, cancelLock := context.WithTimeout(ctx, 5*time.Second)
	defer cancelLock()
	err = NewMigrator(runner, slog.New(slog.NewTextHandler(&logs, nil))).WithLock(lockCtx, func() error {
		atomic.AddInt32(&calls, 1)
		return nil
	})
	require.NoError(t, err, "退化直跑应立即返回")
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls), "fn 在 Run 持锁期间执行：两者不互斥")
	assert.Contains(t, logs.String(), "max_open", "退化应记告警")
	requireAdvisoryLockHeld(t, observer, 1, "WithLock 未取锁：仍只有 Run 的那一把")

	// 放行 Run：正常应用并释放
	unblock()
	res := <-runDone
	require.NoError(t, res.err)
	assert.Equal(t, []string{tag}, res.applied)
	requireAdvisoryLockHeld(t, observer, 0, "Run 返回后锁已释放")
}
