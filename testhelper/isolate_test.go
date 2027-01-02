package testhelper

import (
	"database/sql"
	"os"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gomooth/framework/dbutil/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"server-api/internal/global"
)

func TestDeriveMySQLDSN(t *testing.T) {
	in := "root:@tcp(127.0.0.1:3306)/gomooth_platform?charset=utf8mb4&parseTime=true&loc=Local"
	got, err := deriveMySQLDSN(in, 4321)
	if err != nil {
		t.Fatalf("derive err: %v", err)
	}
	if !strings.HasSuffix(got.db, "_t4321") || !strings.Contains(got.db, "gomooth_platform") {
		t.Errorf("db name = %q, want gomooth_platform_t4321", got.db)
	}
	if !strings.Contains(got.dsn, "/gomooth_platform_t4321?") {
		t.Errorf("dsn = %q, want derived db in dsn", got.dsn)
	}
	if !strings.Contains(got.dsn, "charset=utf8mb4") {
		t.Errorf("dsn = %q, params must be preserved", got.dsn)
	}
	if strings.Contains(got.admin, "_t4321") {
		t.Errorf("admin dsn = %q, must keep base db empty", got.admin)
	}
}

func TestDeriveMySQLDSNIdempotent(t *testing.T) {
	// 幂等语义：已派生形态再次派生不再追加后缀（FormatDSN 会规范化
	// 空密码等写法，故按库名后缀份数断言而非逐字节相等）
	in := "root:@tcp(127.0.0.1:3306)/gomooth_platform_t4321?charset=utf8mb4"
	got, err := deriveMySQLDSN(in, 4321)
	if err != nil {
		t.Fatalf("derive err: %v", err)
	}
	if got.db != "gomooth_platform_t4321" {
		t.Errorf("db = %q, want gomooth_platform_t4321", got.db)
	}
	if strings.Count(got.dsn, "_t4321") != 1 {
		t.Errorf("dsn = %q, suffix must appear exactly once", got.dsn)
	}
}

func TestDeriveSQLiteDSN(t *testing.T) {
	got := deriveSQLiteDSN("storage/db/platform.db", 77)
	if got != "storage/db/platform_t77.db" {
		t.Errorf("sqlite dsn = %q, want storage/db/platform_t77.db", got)
	}
	// 幂等：已派生形态不二次追加
	if again := deriveSQLiteDSN(got, 77); again != got {
		t.Errorf("second derive = %q, want no-op", again)
	}
}

func TestDerivedRedisDB(t *testing.T) {
	for _, c := range []struct {
		slot int64
		want int
	}{
		{0, 5}, {1, 6}, {10, 15}, {11, 5}, {12, 6},
	} {
		if got := derivedRedisDB(c.slot); got != c.want {
			t.Errorf("derivedRedisDB(%d) = %d, want %d", c.slot, got, c.want)
		}
	}
}

func TestDerivePostgreSQLDSN(t *testing.T) {
	in := "host=127.0.0.1 user=postgres dbname=platform port=5432 sslmode=disable TimeZone=Asia/Shanghai"
	schema, got := derivePostgreSQLDSN(in, 4321)
	if schema != "test_t4321" {
		t.Errorf("schema = %q, want test_t4321", schema)
	}
	if !strings.HasSuffix(got, " search_path=test_t4321") {
		t.Errorf("dsn = %q, want suffix ' search_path=test_t4321'", got)
	}
	if !strings.Contains(got, "dbname=platform") || !strings.Contains(got, "TimeZone=Asia/Shanghai") {
		t.Errorf("dsn = %q, params must be preserved", got)
	}
	if strings.Contains(got, "password") {
		t.Errorf("dsn = %q, unexpected password", got)
	}

	// 幂等：已派生形态再次派生原样返回
	schema2, got2 := derivePostgreSQLDSN(got, 4321)
	if schema2 != "test_t4321" || got2 != got {
		t.Errorf("second derive = (%q, %q), want (%q, %q)", schema2, got2, "test_t4321", got)
	}

	// 原串已含 search_path 时追加到末尾，后写者生效
	_, override := derivePostgreSQLDSN("host=127.0.0.1 search_path=public", 4321)
	wantOverride := "host=127.0.0.1 search_path=public search_path=test_t4321"
	if override != wantOverride {
		t.Errorf("override dsn = %q, want %q", override, wantOverride)
	}
}

func TestDerivePostgreSQLDSNURI(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{
			in:   "postgres://u:p@127.0.0.1:5432/platform?sslmode=disable",
			want: "postgres://u:p@127.0.0.1:5432/platform?sslmode=disable&search_path=test_t4321",
		},
		{
			in:   "postgresql://u:p@h/platform",
			want: "postgresql://u:p@h/platform?search_path=test_t4321",
		},
		{
			in:   "postgres://u:p@h/platform?sslmode=disable&",
			want: "postgres://u:p@h/platform?sslmode=disable&search_path=test_t4321",
		},
		{
			in:   "postgres://u:p@h/platform?",
			want: "postgres://u:p@h/platform?search_path=test_t4321",
		},
		{
			in:   "postgres://u:p@h/platform?search_path=public",
			want: "postgres://u:p@h/platform?search_path=public&search_path=test_t4321",
		},
	}
	for _, tc := range cases {
		schema, got := derivePostgreSQLDSN(tc.in, 4321)
		if schema != "test_t4321" {
			t.Errorf("in=%q: schema = %q, want test_t4321", tc.in, schema)
		}
		if got != tc.want {
			t.Errorf("in=%q: dsn = %q, want %q", tc.in, got, tc.want)
		}
		// 幂等
		if _, again := derivePostgreSQLDSN(got, 4321); again != got {
			t.Errorf("in=%q: second derive = %q, want %q", tc.in, again, got)
		}
	}

	// 前缀碰撞边界：原串含 search_path=test_t4321 时，pid=432 不应被误判为已派生
	if _, got := derivePostgreSQLDSN("postgres://u:p@h/platform?search_path=test_t4321", 432); got != "postgres://u:p@h/platform?search_path=test_t4321&search_path=test_t432" {
		t.Errorf("prefix collision URI: got = %q", got)
	}
	if _, got := derivePostgreSQLDSN("host=127.0.0.1 search_path=test_t4321", 432); got != "host=127.0.0.1 search_path=test_t4321 search_path=test_t432" {
		t.Errorf("prefix collision KV: got = %q", got)
	}
}

func TestPostgreSQLDriverRegistered(t *testing.T) {
	for _, name := range sql.Drivers() {
		if name == "pgx" {
			return
		}
	}
	t.Fatal("database/sql 未注册 pgx 驱动：PostgreSQL 管理连接依赖它")
}

// TestIsolateSQLiteDSNReentryKeepsDerivedFile 每轮 setup 重解析配置的形态：
// 首次派生清理同名残留；第二次隔离（入参回到原始 DSN）不得删除本进程已派生的文件。
func TestIsolateSQLiteDSNReentryKeepsDerivedFile(t *testing.T) {
	isolatedSQLiteDSNs = nil
	dir := t.TempDir()
	base := dir + "/base.db"
	pid := os.Getpid()
	derived := deriveSQLiteDSN(base, pid)

	require.NoError(t, os.WriteFile(derived, []byte("stale"), 0o644)) // 上轮异常残留
	require.Equal(t, derived, isolateSQLiteDSN(base, pid))
	_, err := os.Stat(derived)
	require.True(t, os.IsNotExist(err), "首次派生应清理同名残留") // 本轮建库（模拟上一轮 setup 已打开派生库）
	db, err := gorm.Open(sqlite.Open(derived), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB() // gorm.DB 无 Close，关底层 *sql.DB（同款语义）
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.Exec("CREATE TABLE t (id INTEGER)").Error)
	require.NoError(t, db.Exec("INSERT INTO t VALUES (1)").Error)

	require.Equal(t, derived, isolateSQLiteDSN(base, pid)) // 入参复位为原始 DSN 再隔离
	_, err = os.Stat(derived)
	require.NoError(t, err, "重入不得删除在用派生文件")
	require.NoError(t, db.Exec("INSERT INTO t VALUES (2)").Error, "仍可写，非 SQLITE_READONLY")

	cleanupIsolation()
	_, err = os.Stat(derived)
	require.True(t, os.IsNotExist(err), "cleanup 删除本进程派生文件")
	require.Empty(t, isolatedSQLiteDSNs)
}

// TestIsolateSQLiteDSNMemoryNotTracked 内存库不入集合、不触文件系统。
func TestIsolateSQLiteDSNMemoryNotTracked(t *testing.T) {
	isolatedSQLiteDSNs = nil
	require.Equal(t, "file::memory:?cache=shared", isolateSQLiteDSN("file::memory:?cache=shared", 1))
	require.Empty(t, isolatedSQLiteDSNs)
}

// TestIsolationCoversMQRedis MQ 两端（consumer/producer）Redis 测试库随进程
// 派生：isolate 后主连接/具名连接/缓存/锁/消费者/生产者六处 db 同 slot 相等
// 且落在 5-15 派生窗口——两端缺派生时多包并行经 MQ 的用例共用配置 db，同
// topic 跨包串消息；具名连接缺派生即模块连接逃出本进程 slot。
func TestIsolationCoversMQRedis(t *testing.T) {
	mr := miniredis.RunT(t)
	t.Cleanup(global.ResetForTest)

	cfgPath := writeInfraConfigFixture(t, "platform")
	require.NoError(t, SetupTestWithOptions(infraSetupOptions(cfgPath)))

	// 桩位：主连接指向 miniredis（取号 INCR 落内存实例）、sqlite 连接改内存
	// 库（派生不入集合、不触文件系统），三处启用位置开镜像重档形态；两端
	// 预置非派生 db 值，改写缺失即红
	cfg := global.Config()
	cfg.Data.Redis.Addr = mr.Addr()
	cfg.Data.Redis.Enabled = true
	cfg.Data.Cache.Enabled = true
	cfg.Data.Locker.Enabled = true
	matched := false
	for i := range cfg.Data.Persistent.Connects {
		// 按名定位夹具连接，不耦合下标（夹具形态变化时定位不漂）
		if cfg.Data.Persistent.Connects[i].Name == "platform" {
			cfg.Data.Persistent.Connects[i].Dsn = "file::memory:?cache=shared"
			// PG 档下 applyInfraOverrides 已把 platform 连接切为 postgres，桩位换内存库
			// 须连驱动一起改回——驱动与 DSN 成对置位，否则 isolateTestProcess 走错分支
			cfg.Data.Persistent.Connects[i].Driver = "sqlite"
			matched = true
		}
	}
	require.True(t, matched, "夹具连接按名未命中 platform：writeInfraConfigFixture 形态变化时同步更新此查找名")
	cfg.Consumer.Redis.DB = 3
	cfg.Producer.Redis.DB = 3

	require.NoError(t, isolateTestProcess())

	cfg = global.Config()
	db := cfg.Data.Redis.DB
	require.NotEmpty(t, cfg.Data.Redis.Connects, "夹具应含一条具名连接供断言")
	assert.Equal(t, db, cfg.Data.Redis.Connects[0].DB, "具名连接 db 应与主连接同 slot（缺派生即逃出本进程 slot）")
	assert.Equal(t, db, cfg.Data.Cache.Redis.DB, "缓存 db 应与主连接同 slot")
	assert.Equal(t, db, cfg.Data.Locker.Redis.DB, "锁 db 应与主连接同 slot")
	assert.Equal(t, db, cfg.Consumer.Redis.DB, "消费者 db 应与主连接同 slot（缺派生即跨包串消息）")
	assert.Equal(t, db, cfg.Producer.Redis.DB, "生产者 db 应与主连接同 slot（缺派生即跨包串消息）")
	// 派生改写已由上两条相等断言加窗口判定蕴含（预置值 3 不在 5-15 窗口内）
	require.GreaterOrEqual(t, db, derivedRedisBase, "派生 db 应落在 5-15 窗口内")
	require.LessOrEqual(t, db, derivedRedisBase+10, "派生 db 应落在 5-15 窗口内")
}
