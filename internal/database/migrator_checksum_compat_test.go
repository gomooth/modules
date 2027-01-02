package database_test

// 具名迁移 Checksum 补填与存量账本的兼容回归钉：存量部署的 schema_migrations
// 行是「Checksum 列引入之前」应用的——checksum 恒为空串；此后登记项补填非空
// Checksum 不构成「内容已变」，执行器须按名判定已应用、静默跳过（任一侧为空
// 视为兼容，见 database.ErrMigrationChecksumMismatch），只有账本与代码两侧都
// 非空且不等才报错中止。
// 方言覆盖：场景体方言无关（账本 DDL 与断言两方言同形），sqlite 与 PostgreSQL
// 各跑一遍（PG 档按测试配置声明门控，同 migrate_pg_test 的 pgTestDB）。

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/gomooth/framework/dbutil/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"server-api/internal/database"
	"server-api/internal/registry"
)

// runLegacyLedgerScenario 存量空 checksum 账本 × 补填 Checksum 登记项的场景体
// （账本 DDL 与断言方言无关）：预置两行 checksum 为空串的存量记录，同名登记项带
// 非空 Checksum 跑 Migrator.Run——两条存量视为已应用（Up 不执行、不报
// mismatch），第三条新迁移照常执行并留痕（账本记下其非空 checksum）。
func runLegacyLedgerScenario(t *testing.T, db *gorm.DB) {
	t.Helper()

	// 存量账本形态：两行已应用记录，checksum 为空串（Checksum 列引入之前）
	require.NoError(t, db.Exec(
		`CREATE TABLE schema_migrations (name varchar(191) primary key, applied_at timestamp NOT NULL, checksum varchar(64) NOT NULL DEFAULT '')`,
	).Error)
	legacyNames := []string{"0001_legacy_probe", "0002_legacy_probe"}
	for _, name := range legacyNames {
		require.NoError(t, db.Exec(
			`INSERT INTO schema_migrations (name, applied_at, checksum) VALUES (?, ?, '')`, name, time.Now(),
		).Error)
	}

	// 同名登记项补填非空 Checksum + 一条新迁移
	migrations := []registry.Migration{
		{Name: legacyNames[0], Checksum: "20261208", Up: func(context.Context, *gorm.DB) error {
			return assert.AnError // 存量已应用：Up 不得执行
		}},
		{Name: legacyNames[1], Checksum: "20261208", Up: func(context.Context, *gorm.DB) error {
			return assert.AnError
		}},
		{Name: "0003_new_probe", Checksum: "20261222", Up: func(_ context.Context, tx *gorm.DB) error {
			return tx.Exec(`CREATE TABLE checksum_probe (id integer primary key)`).Error
		}},
	}

	applied, err := database.NewMigrator(db, nil).Run(context.Background(), db, migrations)
	require.NoError(t, err, "存量空 checksum 账本与补填 Checksum 的登记项应兼容")
	assert.Equal(t, []string{"0003_new_probe"}, applied, "两条存量视为已应用，仅新迁移被执行")

	// 新迁移留痕且账本记下非空 checksum；存量行原样（checksum 恒空）
	var got []struct {
		Name     string
		Checksum string
	}
	require.NoError(t, db.Table("schema_migrations").Order("name").Find(&got).Error)
	require.Len(t, got, 3)
	assert.Equal(t, "0001_legacy_probe", got[0].Name)
	assert.Empty(t, got[0].Checksum, "存量行 checksum 不被改写")
	assert.Equal(t, "0002_legacy_probe", got[1].Name)
	assert.Empty(t, got[1].Checksum)
	assert.Equal(t, "0003_new_probe", got[2].Name)
	assert.Equal(t, "20261222", got[2].Checksum, "新迁移应记下登记项的非空 checksum")
	assert.True(t, db.Migrator().HasTable("checksum_probe"), "新迁移的 Up 应已执行")
}

// TestNamedMigrationsCompatibleWithLegacyLedger_sqlite sqlite 档（开箱即跑）。
func TestNamedMigrationsCompatibleWithLegacyLedger_sqlite(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "ledger.db")+"?_busy_timeout=5000"), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	runLegacyLedgerScenario(t, db)
}

// TestNamedMigrationsCompatibleWithLegacyLedger_pg PostgreSQL 档（按测试配置
// 声明的方言门控，PG_TEST_DSN 显式注入视同开启；场景表自带建删，不留痕共享库）。
func TestNamedMigrationsCompatibleWithLegacyLedger_pg(t *testing.T) {
	db := pgTestDB(t)
	t.Cleanup(func() {
		_ = db.Exec(`DROP TABLE IF EXISTS checksum_probe CASCADE`).Error
		_ = db.Exec(`DROP TABLE IF EXISTS schema_migrations CASCADE`).Error
	})
	// 共享 PG 库防串台：先清同代残留（上轮 Cleanup 未跑的中断残留）
	require.NoError(t, db.Exec(`DROP TABLE IF EXISTS checksum_probe CASCADE`).Error)
	require.NoError(t, db.Exec(`DROP TABLE IF EXISTS schema_migrations CASCADE`).Error)

	runLegacyLedgerScenario(t, db)
}
