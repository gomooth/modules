// 迁移链接线测试补强：具名迁移按执行期求得的 DBConnect 落各自目标连接
// （Up 收到的句柄即该迁移声明的连接，缺省连接不串线）；默认执行器
// （*database.Migrator）真实执行并在 platform 留痕 schema_migrations。
// 夹具复用 migrate_test.go 的同包先例（sqlite 文件库 + config.Swap 内存态配置）。

package global

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"server-api/internal/registry"
)

// TestMigrateDataUsesMigrationConnection 具名迁移按执行期求得的连接名执行：
// Migration.DBConnect 是函数，登记期不求值（登记先于配置解析，此时求值恒得
// platform），MigrateData 在执行期调用它取连接名——登记时函数尚不返回目标
// 连接名、登记后才改为返回第二个连接名，断言 Up 收到的是执行期的连接（建表
// 落在该连接的库）；DBConnect 为 nil 与返回 platform 的迁移在 platform 上
// 执行；应用记录 schema_migrations 只在 platform 上。连接名取不到时返回点名
// 该连接的明确错误，且先于任何迁移执行（不留下部分应用的库）。
func TestMigrateDataUsesMigrationConnection(t *testing.T) {
	swapMigrateConfig(t, true, true)

	platform := ensureMigratePlatform(t)
	const secondName = "test-migrate-second"
	second := registerMigrateDB(t, secondName)

	// 迁移名与探针表名逐次唯一：platform 可能为其它用例登记的复用连接
	// （上一迭代建的表与记录仍在）
	suffix := time.Now().UnixNano()
	platformTable := fmt.Sprintf("platform_default_probe_%d", suffix)
	secondTable := fmt.Sprintf("second_probe_%d", suffix)

	// 登记期：连接名函数尚不返回目标连接名（生产中登记先于配置解析，模块
	// 的连接名函数此时恒得 platform）；登记结束后才改为返回第二连接名。
	connectName := "platform"
	var gotDefault, gotSecond, gotPlatform *gorm.DB
	migrations := []registry.Migration{
		{
			Name: fmt.Sprintf("test-%d-platform-default", suffix),
			Up: func(_ context.Context, db *gorm.DB) error {
				gotDefault = db
				return db.Exec("CREATE TABLE " + platformTable + " (id integer primary key)").Error
			},
		},
		{
			Name:      fmt.Sprintf("test-%d-second", suffix),
			DBConnect: func() string { return connectName },
			Up: func(_ context.Context, db *gorm.DB) error {
				gotSecond = db
				return db.Exec("CREATE TABLE " + secondTable + " (id integer primary key)").Error
			},
		},
		{
			Name:      fmt.Sprintf("test-%d-platform-explicit", suffix),
			DBConnect: func() string { return "platform" },
			Up: func(_ context.Context, db *gorm.DB) error {
				gotPlatform = db
				return nil
			},
		},
	}
	for _, mig := range migrations {
		require.NoError(t, registry.RegisterMigrationVersioned(mig))
	}

	// 登记之后才让函数返回目标连接名：MigrateData 须在执行期求值
	connectName = secondName

	require.NoError(t, MigrateData())

	// Up 收到的连接
	assertSamePool(t, platform, gotDefault, "DBConnect 为空 → platform")
	assertSamePool(t, second, gotSecond, "DBConnect 指向的迁移应在其自身连接上执行")
	assertSamePool(t, platform, gotPlatform, "DBConnect 显式 platform")

	// 建表落在各自的库
	assert.True(t, platform.Migrator().HasTable(platformTable), "缺省迁移应作用于 platform")
	assert.True(t, second.Migrator().HasTable(secondTable), "第二连接的迁移应建在其自身连接上")
	assert.False(t, platform.Migrator().HasTable(secondTable), "第二连接的迁移不得建到 platform")

	// 应用记录只在 platform
	var names []string
	require.NoError(t, platform.Table("schema_migrations").
		Where("name IN ?", []string{migrations[0].Name, migrations[1].Name, migrations[2].Name}).
		Order("name").Pluck("name", &names).Error)
	assert.Len(t, names, 3, "三条迁移都应留痕于 platform")
	assert.False(t, second.Migrator().HasTable("schema_migrations"), "应用记录表只在 platform 上")

	// 连接名取不到：点名该连接的明确错误，且先于任何迁移执行
	registry.ResetForTest()
	var okCalls, ghostCalls int
	require.NoError(t, registry.RegisterMigrationVersioned(registry.Migration{
		Name: fmt.Sprintf("test-%d-before-ghost", suffix),
		Up: func(context.Context, *gorm.DB) error {
			okCalls++
			return nil
		},
	}))
	require.NoError(t, registry.RegisterMigrationVersioned(registry.Migration{
		Name:      fmt.Sprintf("test-%d-ghost", suffix),
		DBConnect: func() string { return "test-migrate-ghost" },
		Up: func(context.Context, *gorm.DB) error {
			ghostCalls++
			return nil
		},
	}))

	err := MigrateData()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "test-migrate-ghost", "错误应点名取不到的连接名")
	assert.Zero(t, okCalls, "连接名取不到时不得先行执行其它迁移")
	assert.Zero(t, ghostCalls)
}

// TestMigrateVersionedUsesRealMigrator 默认执行器（*database.Migrator）接线：
// 分组后的迁移经真实执行器执行并留痕 schema_migrations（非替身执行器）。
func TestMigrateVersionedUsesRealMigrator(t *testing.T) {
	swapMigrateConfig(t, true, true)
	platform := ensureMigratePlatform(t)

	// 迁移名逐次唯一：platform 可能为其它用例登记的复用连接（上一迭代的记录仍在）
	suffix := time.Now().UnixNano()
	migrations := []registry.Migration{
		{Name: fmt.Sprintf("real-p-1-%d", suffix), Up: func(_ context.Context, db *gorm.DB) error { return nil }},
		{Name: fmt.Sprintf("real-p-2-%d", suffix), Up: func(_ context.Context, db *gorm.DB) error { return nil }},
	}

	require.NoError(t, migrateVersioned(context.Background(), migrations))

	var names []string
	require.NoError(t, platform.Table("schema_migrations").
		Where("name IN ?", []string{migrations[0].Name, migrations[1].Name}).
		Order("name").Pluck("name", &names).Error)
	assert.Len(t, names, 2, "两条迁移都应经真实执行器留痕")
}
