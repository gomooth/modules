package database_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gomooth/framework/dbutil"
	"github.com/gomooth/framework/dbutil/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"server-api/internal/database"
	"server-api/testhelper"
)

type pgProbe struct {
	ID    uint   `gorm:"primaryKey"`
	Title string `gorm:"size:32;comment:标题"`

	CreatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	UpdatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	DeletedAt gorm.DeletedAt `gorm:"index"`
}

func (*pgProbe) TableName() string { return "upd_probe_pg_test" }

type pgProbeNoTime struct {
	ID    uint   `gorm:"primaryKey"`
	Title string `gorm:"size:32"`
}

func (*pgProbeNoTime) TableName() string { return "upd_probe_pg_no_time_test" }

type pgProbeNoPK struct {
	Title string `gorm:"size:32"`
}

func (*pgProbeNoPK) TableName() string { return "upd_probe_pg_no_pk_test" }

func pgTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	if testing.Short() {
		t.Skip("short mode: skip PostgreSQL migration tests")
	}

	// 门控以测试配置声明的驱动为准（PG_TEST_DSN 显式注入视同开启）；连接串
	// 环境串优先于配置声明串——与 setup 的 PostgreSQL 档切换同一次序
	testhelper.SkipUnlessDialect(t, "postgres")
	dsn := testhelper.TestDSN("postgres")
	if dsn == "" {
		t.Skip("测试配置与环境变量 PG_TEST_DSN 均无 PostgreSQL 连接，跳过 PostgreSQL 用例")
	}

	connName := fmt.Sprintf("pg-migrate-test-%d-%d", os.Getpid(), time.Now().UnixNano())
	db, err := dbutil.Connect(&dbutil.Option{
		Name: connName,
		Config: &dbutil.ConnectConfig{
			Driver: "postgres",
			Dsn:    dsn,
		},
	})
	if err != nil {
		t.Fatalf("连接 PostgreSQL 测试库失败: %v", err)
	}

	// LIFO 清理：先删探针表，再关连接
	t.Cleanup(func() { _ = dbutil.Close(connName) })
	dropPGProbes(t, db)
	t.Cleanup(func() { dropPGProbes(t, db) })

	return db
}

func dropPGProbes(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, tbl := range []string{
		"upd_probe_pg_test",
		"upd_probe_pg_no_time_test",
		"upd_probe_pg_no_pk_test",
		"upd_probe_pg_id1_test",
	} {
		require.NoError(t, db.Exec(`DROP TABLE IF EXISTS "`+tbl+`" CASCADE`).Error)
	}
}

func pgTriggerCount(t *testing.T, db *gorm.DB, table string) int64 {
	t.Helper()
	var count int64
	err := db.Raw(`
		SELECT COUNT(*)
		FROM pg_trigger t
		JOIN pg_class c ON t.tgrelid = c.oid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = current_schema()
		  AND c.relname = ?
		  AND t.tgname = 'gorm_set_updated_at'
		  AND NOT t.tgisinternal
	`, table).Scan(&count).Error
	require.NoError(t, err)
	return count
}

type sqlRecorder struct {
	mu   sync.Mutex
	sqls []string
}

func (r *sqlRecorder) LogMode(gormlogger.LogLevel) gormlogger.Interface { return r }
func (r *sqlRecorder) Info(context.Context, string, ...any)             {}
func (r *sqlRecorder) Warn(context.Context, string, ...any)             {}
func (r *sqlRecorder) Error(context.Context, string, ...any)            {}
func (r *sqlRecorder) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	sql, _ := fc()
	r.mu.Lock()
	r.sqls = append(r.sqls, sql)
	r.mu.Unlock()
}

func (r *sqlRecorder) countWithPrefix(prefixes ...string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, sql := range r.sqls {
		upper := strings.ToUpper(strings.TrimSpace(sql))
		for _, p := range prefixes {
			if strings.HasPrefix(upper, strings.ToUpper(p)) {
				count++
				break
			}
		}
	}
	return count
}

func TestAutoMigratePostgreSQLTableAndComments(t *testing.T) {
	db := pgTestDB(t)

	const comment = "探针 ' ? ; 100% -- 表"
	require.NoError(t, database.AutoMigrateWithComment(db, &pgProbe{}, comment), "首次迁移")
	require.True(t, db.Migrator().HasTable(&pgProbe{}), "表应已创建")

	var tableComment string
	require.NoError(t, db.Raw(`SELECT obj_description('"upd_probe_pg_test"'::regclass)`).Scan(&tableComment).Error)
	assert.Equal(t, comment, tableComment, "表注释应落库且特殊字符逐字相等")

	var colComment string
	require.NoError(t, db.Raw(`SELECT col_description('"upd_probe_pg_test"'::regclass, 2)`).Scan(&colComment).Error)
	assert.Equal(t, "标题", colComment, "列注释应由驱动原生落库")
}

func TestAutoMigratePostgreSQLRerunNoDdl(t *testing.T) {
	db := pgTestDB(t)

	require.NoError(t, database.AutoMigrateWithComment(db, &pgProbe{}, "探针表"))
	require.NoError(t, db.Create(&pgProbe{Title: "kept"}).Error)

	rec := &sqlRecorder{}
	recDB := db.Session(&gorm.Session{Logger: rec})
	require.NoError(t, database.AutoMigrateWithComment(recDB, &pgProbe{}, "探针表"))

	assert.Equal(t, 0, rec.countWithPrefix("ALTER TABLE", "CREATE TABLE", "CREATE INDEX", "DROP "), "重复迁移不应发出表/索引 DDL")
	assert.Equal(t, 1, rec.countWithPrefix("COMMENT ON TABLE"), "重复迁移应幂等执行一次表注释")
	assert.Equal(t, 1, rec.countWithPrefix("CREATE OR REPLACE TRIGGER"), "重复迁移应幂等重建一次触发器")
	assert.Equal(t, 0, rec.countWithPrefix("CREATE FUNCTION"), "触发器函数已存在时不应重复创建")
	assert.EqualValues(t, 1, pgTriggerCount(t, db, "upd_probe_pg_test"), "触发器数量应为 1")

	var rows int64
	require.NoError(t, db.Model(&pgProbe{}).Count(&rows).Error)
	assert.EqualValues(t, 1, rows, "重复迁移后既有数据行应保留")
}

func TestAutoMigratePostgreSQLUpdatedAtTrigger(t *testing.T) {
	db := pgTestDB(t)

	require.NoError(t, database.AutoMigrateWithComment(db, &pgProbe{}, "探针表"))
	assert.EqualValues(t, 1, pgTriggerCount(t, db, "upd_probe_pg_test"))

	row := pgProbe{Title: "x"}
	require.NoError(t, db.Create(&row).Error)
	require.EqualValues(t, 2, row.ID, "迁移后空表首个自增 id 应为 2（id 1 保留）")

	var before time.Time
	require.NoError(t, db.Raw(`SELECT updated_at FROM upd_probe_pg_test WHERE id = 2`).Scan(&before).Error)

	time.Sleep(20 * time.Millisecond)
	require.NoError(t, db.Exec(`UPDATE upd_probe_pg_test SET title = 'y' WHERE id = 2`).Error)

	var afterBare time.Time
	require.NoError(t, db.Raw(`SELECT updated_at FROM upd_probe_pg_test WHERE id = 2`).Scan(&afterBare).Error)
	assert.True(t, afterBare.After(before), "裸 SQL 修改字段后 updated_at 应自动前进")

	time.Sleep(100 * time.Millisecond)
	require.NoError(t, db.Exec(`UPDATE upd_probe_pg_test SET title = 'y' WHERE id = 2`).Error)

	var afterNoop time.Time
	require.NoError(t, db.Raw(`SELECT updated_at FROM upd_probe_pg_test WHERE id = 2`).Scan(&afterNoop).Error)
	assert.True(t, afterNoop.Equal(afterBare), "裸 SQL 未变更任何字段时 updated_at 应保持不变")

	fixed := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	require.NoError(t, db.Exec(`UPDATE upd_probe_pg_test SET updated_at = ? WHERE id = 2`, fixed).Error)

	var afterManual time.Time
	require.NoError(t, db.Raw(`SELECT updated_at FROM upd_probe_pg_test WHERE id = 2`).Scan(&afterManual).Error)
	assert.True(t, afterManual.Equal(fixed), "显式指定 updated_at 时触发器不应覆盖")

	require.NoError(t, db.Model(&pgProbe{}).Where("id = ?", 2).Update("title", "g").Error)

	var afterGorm time.Time
	require.NoError(t, db.Raw(`SELECT updated_at FROM upd_probe_pg_test WHERE id = 2`).Scan(&afterGorm).Error)
	assert.True(t, afterGorm.After(fixed), "gorm 更新字段后 updated_at 应晚于此前固定值")
}

// TestAutoMigratePostgreSQLUpdatedAtTriggerCoversGormSkipPaths 钉死契约：
// gorm「跳过 updated_at」的写法（UpdateColumns/UpdateColumn/Select 限定列）
// 与显式写回旧值同样被触发器刷新——触发器无法区分 SET 未含该列与写回旧值。
// updated_at 是库层维护的行版本时间，语义化时间戳（最近探测时间等）
// 另立列。行为已如此，本用例为契约守护。
func TestAutoMigratePostgreSQLUpdatedAtTriggerCoversGormSkipPaths(t *testing.T) {
	db := pgTestDB(t)

	require.NoError(t, database.AutoMigrateWithComment(db, &pgProbe{}, "探针表"))
	assert.EqualValues(t, 1, pgTriggerCount(t, db, "upd_probe_pg_test"))

	row := pgProbe{Title: "x"}
	require.NoError(t, db.Create(&row).Error)

	fixed := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	setFixed := func() {
		t.Helper()
		require.NoError(t, db.Exec(`UPDATE upd_probe_pg_test SET updated_at = ? WHERE id = ?`, fixed, row.ID).Error)
	}
	updatedAt := func() time.Time {
		t.Helper()
		var at time.Time
		require.NoError(t, db.Raw(`SELECT updated_at FROM upd_probe_pg_test WHERE id = ?`, row.ID).Scan(&at).Error)
		return at
	}

	// 四条刷新路径：各先置回固定值，写后 updated_at 应前进
	setFixed()
	time.Sleep(50 * time.Millisecond)
	require.NoError(t, db.Model(&pgProbe{}).Where("id = ?", row.ID).
		UpdateColumns(map[string]any{"title": "skip-columns-map"}).Error)
	assert.True(t, updatedAt().After(fixed), "UpdateColumns 跳过 updated_at 时触发器仍应刷新")

	setFixed()
	time.Sleep(50 * time.Millisecond)
	require.NoError(t, db.Model(&pgProbe{}).Where("id = ?", row.ID).
		UpdateColumn("title", "skip-column-single").Error)
	assert.True(t, updatedAt().After(fixed), "UpdateColumn 跳过 updated_at 时触发器仍应刷新")

	setFixed()
	time.Sleep(50 * time.Millisecond)
	require.NoError(t, db.Model(&pgProbe{}).Where("id = ?", row.ID).
		Select("title").Updates(map[string]any{"title": "skip-select"}).Error)
	assert.True(t, updatedAt().After(fixed), "Select 限定列且 SET 未含 updated_at 时触发器仍应刷新")

	setFixed()
	time.Sleep(50 * time.Millisecond)
	require.NoError(t, db.Model(&pgProbe{}).Where("id = ?", row.ID).
		Updates(map[string]any{"title": "plain-updates"}).Error)
	assert.True(t, updatedAt().After(fixed), "Updates 默认写法 updated_at 应前进")

	// 显式写回旧值不保留：SET 含 updated_at 列即视为变更，触发器覆盖为当前时间
	setFixed()
	require.NoError(t, db.Model(&pgProbe{}).Where("id = ?", row.ID).
		Updates(map[string]any{"title": "write-back", "updated_at": fixed}).Error)
	assert.False(t, updatedAt().Equal(fixed), "显式写回旧值不应保留——触发器覆盖为当前时间")
}

func TestAutoMigratePostgreSQLNoUpdatedAtNoTrigger(t *testing.T) {
	db := pgTestDB(t)

	require.NoError(t, database.AutoMigrateWithComment(db, &pgProbeNoTime{}, "无时间列表"))
	assert.EqualValues(t, 0, pgTriggerCount(t, db, "upd_probe_pg_no_time_test"), "无 updated_at 列的表不应建触发器")
}

func TestAutoMigratePostgreSQLAlignsSequence(t *testing.T) {
	db := pgTestDB(t)

	require.NoError(t, database.AutoMigrateWithComment(db, &pgProbe{}, "探针表"))
	first := pgProbe{Title: "first"}
	require.NoError(t, db.Create(&first).Error)
	assert.EqualValues(t, 2, first.ID, "空表迁移后首个自增 id 应为 2（id 1 保留）")

	// 删表重建后：显式主键 1 落库不推进序列，迁移的对齐把下一条推回 max+1
	require.NoError(t, db.Exec(`DROP TABLE IF EXISTS "upd_probe_pg_test" CASCADE`).Error)
	require.NoError(t, database.AutoMigrateWithComment(db, &pgProbe{}, "探针表"))

	require.NoError(t, db.Create(&pgProbe{ID: 1, Title: "seed"}).Error)
	next := pgProbe{Title: "auto"}
	require.NoError(t, db.Create(&next).Error)
	assert.EqualValues(t, 2, next.ID, "空表自增起点为 2，显式 id=1 不占用自增位")

	require.NoError(t, database.AutoMigrateWithComment(db, &pgProbe{}, "探针表"))
	after := pgProbe{Title: "after-align"}
	require.NoError(t, db.Create(&after).Error)
	assert.EqualValues(t, 3, after.ID, "迁移对齐序列后下一条自增应为最大 id + 1")
}

func TestAlignSequencePostgreSQL(t *testing.T) {
	db := pgTestDB(t)

	require.NoError(t, database.AutoMigrateWithComment(db, &pgProbe{}, "探针表"))
	require.NoError(t, db.Create(&pgProbe{ID: 7, Title: "seed"}).Error)
	require.NoError(t, db.Create(&pgProbe{ID: 9, Title: "seed"}).Error)

	require.NoError(t, database.AlignSequence(db, &pgProbe{}))

	next := pgProbe{Title: "auto"}
	require.NoError(t, db.Create(&next).Error)
	assert.EqualValues(t, 10, next.ID, "下一次自增应为最大 id + 1")

	assert.NoError(t, database.AlignSequence(db, &pgProbeNoPK{}), "无主键模型应无操作")
}

// id1Probe 用户表等价的探针（uint 自增主键），验证迁移后空表首个自增 id
// 为 2——真实 users 表归 account 模块（平台测试不 import 模块），自增起点
// 语义按模型逐表生效，探针同构可代。
type id1Probe struct {
	ID    uint   `gorm:"primaryKey"`
	Title string `gorm:"size:32"`
}

func (*id1Probe) TableName() string { return "upd_probe_pg_id1_test" }

// TestAutoMigratePostgreSQLReservesFirstID 钉死迁移后空表首个自增 id 为 2
// （id 1 保留给种子管理员）；显式写入 id=1 后 AlignSequence 下一条回到
// max+1，后续自增不再撞主键。
func TestAutoMigratePostgreSQLReservesFirstID(t *testing.T) {
	db := pgTestDB(t)

	require.NoError(t, database.AutoMigrateWithComment(db, &id1Probe{}, "id 保留探针"))
	first := id1Probe{Title: "first"}
	require.NoError(t, db.Create(&first).Error)
	assert.EqualValues(t, 2, first.ID, "迁移后空表首个自增 id 应为 2")

	require.NoError(t, db.Migrator().DropTable(&id1Probe{}))
	require.NoError(t, database.AutoMigrateWithComment(db, &id1Probe{}, "id 保留探针"))
	require.NoError(t, db.Exec(`INSERT INTO upd_probe_pg_id1_test (id, title) VALUES (1, 'seed')`).Error)
	require.NoError(t, database.AlignSequence(db, &id1Probe{}))

	after := id1Probe{Title: "after"}
	require.NoError(t, db.Create(&after).Error)
	assert.EqualValues(t, 2, after.ID, "显式 id=1 后对齐序列，下一条自增应为 2")
}

func TestAlignSequenceNonPostgreSQLNoop(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/seq.db"), &gorm.Config{})
	require.NoError(t, err)

	assert.NoError(t, database.AlignSequence(db, &pgProbe{}))
}
