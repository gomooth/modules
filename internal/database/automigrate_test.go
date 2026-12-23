package database_test

import (
	"strings"
	"testing"
	"time"

	"github.com/gomooth/framework/dbutil/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"server-api/internal/database"
	"server-api/testhelper"
)

// 迁移禁外键：模板规则「禁止外键约束，引用外部表 id 做软约束」。
// 模型关联（has-many foreignKey tag）不得让迁移器生成 FOREIGN KEY 约束。

type fkParent struct {
	ID    uint      `gorm:"primaryKey"`
	Items []fkChild `gorm:"foreignKey:ParentID"`
}

type fkChild struct {
	ID       uint `gorm:"primaryKey"`
	ParentID uint
}

// TestAutoMigrateSkipsForeignKey 迁移入口应禁用关联外键创建：
// AutoMigrateWithComment 对带 has-many 关联的模型组，
// 从表不得生成 FOREIGN KEY 约束（sqlite: PRAGMA foreign_key_list 为空）。
func TestAutoMigrateSkipsForeignKey(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/fk.db"), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Info),
	})
	require.NoError(t, err)

	require.NoError(t, database.AutoMigrateWithComment(db, &fkParent{}, "父表"), "主表迁移")
	require.NoError(t, database.AutoMigrateWithComment(db, &fkChild{}, "子表"), "子表迁移")

	var fks []map[string]any
	require.NoError(t, db.Raw("PRAGMA foreign_key_list(fk_children)").Scan(&fks).Error)
	assert.Empty(t, fks, "迁移不得生成外键约束（关联仅存 id 软引用），实际: %v", fks)
}

// updProbe 迁移探针模型（三时间字段列末形态——repository-standard）。
type updProbe struct {
	ID    uint   `gorm:"primaryKey"`
	Title string `gorm:"size:32"`
	State int8

	CreatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	UpdatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	DeletedAt gorm.DeletedAt `gorm:"index"`
}

func (*updProbe) TableName() string { return "upd_probe_test" }

// mysqlTestDB 测试配置声明的 mysql 连接：方言门控以配置声明为准（未声明即
// 跳过——CI sqlite 形态），不按连通性判定；声明后的连接失败显式报错而非
// 静默跳过（与 pgTestDB 同一口径）。病态配置（声明 mysql 但连接串为空）同
// migrator_lock_test.go 的 pgTestDSN 口径：显式跳过并注明，不把空串当可用串
// 去开门——误配置无害缺测，FAIL 反而把它升格为构建红；真连接失败仍 Fatalf
// fail-loud。
func mysqlTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	testhelper.SkipUnlessDialect(t, "mysql")
	dsn := strings.TrimSpace(testhelper.TestDSN("mysql"))
	if dsn == "" {
		t.Skipf("测试配置已声明 mysql 但连接串为空（检查配置），跳过 MySQL 用例")
	}
	db, err := gorm.Open(mysql.New(mysql.Config{
		DSN:                      dsn,
		DisableDatetimePrecision: true, // 对齐 dbutil 生产连接（MySQL 5.6 前兼容）
	}), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	if err != nil {
		t.Fatalf("连接 MySQL 测试库失败: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Exec("DROP TABLE IF EXISTS upd_probe_test").Error
	})
	_ = db.Exec("DROP TABLE IF EXISTS upd_probe_test").Error
	return db
}

// TestAutoMigrateAddsOnUpdateForMySQL mysql 列 ON UPDATE 补丁：DDL 层
// `ON UPDATE CURRENT_TIMESTAMP` 防御非 gorm 写入（应用层 gorm 约定已兜底
// gorm 路径）；幂等（二跑不炸不变形）。
func TestAutoMigrateAddsOnUpdateForMySQL(t *testing.T) {
	db := mysqlTestDB(t)

	require.NoError(t, database.AutoMigrateWithComment(db, &updProbe{}, "探针"), "首次迁移")

	var tblName, ddl string
	require.NoError(t, db.Raw("SHOW CREATE TABLE upd_probe_test").Row().Scan(&tblName, &ddl))
	if !strings.Contains(ddl, "ON UPDATE CURRENT_TIMESTAMP") {
		t.Fatalf("updated_at 应带 ON UPDATE CURRENT_TIMESTAMP:\n%s", ddl)
	}

	// 幂等：二跑不炸
	require.NoError(t, database.AutoMigrateWithComment(db, &updProbe{}, "探针"), "重复迁移幂等")

	// 列序归位：三时间列物理移到表末（ORDINAL_POSITION 断言）
	var maxBiz int
	require.NoError(t, db.Raw("SELECT COALESCE(MAX(ORDINAL_POSITION), 0) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'upd_probe_test' AND COLUMN_NAME NOT IN ('created_at', 'updated_at', 'deleted_at')").Scan(&maxBiz).Error)
	for _, col := range []string{"created_at", "updated_at", "deleted_at"} {
		var pos int
		require.NoError(t, db.Raw("SELECT ORDINAL_POSITION FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'upd_probe_test' AND COLUMN_NAME = ?", col).Scan(&pos).Error)
		assert.Greater(t, pos, maxBiz, "时间列 %s 应在业务列之后", col)
	}

	// 行为级：非 gorm 写入（裸 SQL UPDATE）updated_at 自动前进
	now := time.Now()
	require.NoError(t, db.Exec("INSERT INTO upd_probe_test (title, state, created_at, updated_at) VALUES ('x', 1, ?, ?)", now, now).Error)
	time.Sleep(1100 * time.Millisecond)
	require.NoError(t, db.Exec("UPDATE upd_probe_test SET state = 0 WHERE title = 'x'").Error)
	var updatedAt time.Time
	require.NoError(t, db.Raw("SELECT updated_at FROM upd_probe_test WHERE title = 'x'").Scan(&updatedAt).Error)
	assert.True(t, updatedAt.After(now), "裸 SQL UPDATE 后 updated_at 应自动前进（DDL 层 ON UPDATE）")
}

// TestAutoMigrateOnUpdateSqliteNoop sqlite 形态：ON UPDATE 补丁跳过不炸。
func TestAutoMigrateOnUpdateSqliteNoop(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/upd.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, database.AutoMigrateWithComment(db, &updProbe{}, "探针"))
}
