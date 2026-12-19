// audit 具名版本化迁移测试：三条迁移经真实执行器入账（forward-only——账本已
// 记不再执行）、关闭态经跳过哨兵零记账不建表、关闭起跑后开启重启补建。各用例
// 起跑先清空审计两表与账本，同进程跨用例与复跑（-count=2）互不残留。

package audit

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/database"
	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/audit/internal/dao"
	"server-api/modules/audit/internal/model"
)

// auditMigrationNames 三条具名迁移的名字与执行顺序（迁移名是账本主键，
// 不得改名或重排）。
var auditMigrationNames = []string{
	"0001_audit_baseline",
	"0002_audit_domain_logs",
	"0003_audit_domain_created_at_index",
}

// setAuditEnabled 换入审计开关内存态（[server.admin].audit.enabled，
// 用例结束还原）。
func setAuditEnabled(t *testing.T, enabled bool) {
	t.Helper()
	cfg := config.Current()
	old := cfg.Server.Admin.Audit.Enabled
	cfg.Server.Admin.Audit.Enabled = enabled
	t.Cleanup(func() { cfg.Server.Admin.Audit.Enabled = old })
}

// resetAuditMigrateSchema 清空审计两表与迁移账本：每用例从全新库起跑，
// 不受前序用例（含门控测试直连 Up 建表）与进程复跑残留影响；派生库进程级
// 隔离，跨进程无交集。
func resetAuditMigrateSchema(t *testing.T) {
	t.Helper()
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	for _, table := range []string{"audit_logs", "domain_audit_logs", "schema_migrations"} {
		if db.Migrator().HasTable(table) {
			require.NoError(t, db.Migrator().DropTable(table), "清空表 %s 失败", table)
		}
	}
}

// auditMigrations 登记并取出 audit 三条具名迁移（登记顺序即执行顺序，须与
// 名字序一致）。
func auditMigrations(t *testing.T) []registry.Migration {
	t.Helper()
	t.Cleanup(registry.ResetForTest) // 登记态随用例还原（复跑幂等）
	registerMigration()
	var out []registry.Migration
	for _, m := range registry.MigrationsVersioned() {
		for _, name := range auditMigrationNames {
			if m.Name == name {
				out = append(out, m)
				break
			}
		}
	}
	require.Len(t, out, len(auditMigrationNames), "audit 三条具名迁移应全部登记")
	for i, m := range out {
		require.Equal(t, auditMigrationNames[i], m.Name, "登记顺序应与名字序一致")
	}
	return out
}

// TestMigrateVersionedLedgerWhenEnabled 开启态：三条按序应用并全量入账，
// 两表与领域审计 created_at 索引落库；再跑一轮账本已记、applied 为空。
func TestMigrateVersionedLedgerWhenEnabled(t *testing.T) {
	setAuditEnabled(t, true)
	resetAuditMigrateSchema(t)
	migrations := auditMigrations(t)

	ctx := context.Background()
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)

	applied, err := database.NewMigrator(db, nil).Run(ctx, db, migrations)
	require.NoError(t, err)
	assert.Equal(t, auditMigrationNames, applied, "首跑应按序应用三条并全量入账")

	assert.True(t, db.Migrator().HasTable("audit_logs"), "audit_logs 表应存在")
	assert.True(t, db.Migrator().HasTable("domain_audit_logs"), "domain_audit_logs 表应存在")
	assert.True(t, db.Migrator().HasIndex(&model.DomainAuditLog{}, "CreatedAt"),
		"领域审计 created_at 索引应存在")

	// forward-only：账本已记的迁移不再执行
	applied, err = database.NewMigrator(db, nil).Run(ctx, db, migrations)
	require.NoError(t, err)
	assert.Empty(t, applied, "已应用的库不应再执行（forward-only）")
}

// TestMigrateVersionedSkippedWhenDisabled 关闭态：Up 返回跳过哨兵——执行器
// 零报错零记账（账本表已建但零行），两表不建。
func TestMigrateVersionedSkippedWhenDisabled(t *testing.T) {
	setAuditEnabled(t, false)
	resetAuditMigrateSchema(t)
	migrations := auditMigrations(t)

	ctx := context.Background()
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)

	applied, err := database.NewMigrator(db, nil).Run(ctx, db, migrations)
	require.NoError(t, err)
	assert.Empty(t, applied, "关闭态不应有迁移入账")

	assert.True(t, db.Migrator().HasTable("schema_migrations"), "账本表应由执行器建立")
	var cnt int64
	require.NoError(t, db.Table("schema_migrations").Count(&cnt).Error)
	assert.Zero(t, cnt, "关闭态不应记账（跳过哨兵不落账本行）")

	assert.False(t, db.Migrator().HasTable("audit_logs"), "关闭态不应建 audit_logs")
	assert.False(t, db.Migrator().HasTable("domain_audit_logs"), "关闭态不应建 domain_audit_logs")
}

// TestMigrateVersionedDisabledThenEnabledBuilds 关闭态起跑不建表不记账，
// 开启后重启（再一轮 Run）补建两表、账本三行。
func TestMigrateVersionedDisabledThenEnabledBuilds(t *testing.T) {
	resetAuditMigrateSchema(t)
	migrations := auditMigrations(t)

	ctx := context.Background()
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)

	// 关闭：跳过，零记账零建表
	setAuditEnabled(t, false)
	applied, err := database.NewMigrator(db, nil).Run(ctx, db, migrations)
	require.NoError(t, err)
	assert.Empty(t, applied, "关闭态不应有迁移入账")

	// 开启（重启后）：补建全部三条
	setAuditEnabled(t, true)
	applied, err = database.NewMigrator(db, nil).Run(ctx, db, migrations)
	require.NoError(t, err)
	assert.Equal(t, auditMigrationNames, applied, "开启后重启应补建全部三条")

	assert.True(t, db.Migrator().HasTable("audit_logs"), "audit_logs 表应存在")
	assert.True(t, db.Migrator().HasTable("domain_audit_logs"), "domain_audit_logs 表应存在")

	var cnt int64
	require.NoError(t, db.Table("schema_migrations").Count(&cnt).Error)
	assert.Equal(t, int64(len(auditMigrationNames)), cnt, "账本应三行")
}
