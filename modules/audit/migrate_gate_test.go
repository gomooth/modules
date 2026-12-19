package audit

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/database"
	"server-api/internal/global"
	"server-api/modules/audit/internal/dao"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// TestMigrateEnabledGate 迁移门控（enabled 缺省关、显式开）：Up 的门控先于
// 连接使用——关闭态返回跳过哨兵（db 传 nil 也到不了使用处，不存在连接名同理，
// 不触连接）；开启态三个 Up 对真实连接幂等执行、基线表落库。目标连接取不到
// （配置笔误）的守护在 internal/global 的
// TestMigrateDataResolvesAllConnectsBeforeRunning（连接解析是 MigrateData 的
// 职责，Up 不再自取连接）。
func TestMigrateEnabledGate(t *testing.T) {
	cfg := config.Current()
	if cfg.Modules == nil { // 测试配置无 [modules] 段：nil map 直写 panic
		cfg.Modules = map[string]config.ModuleConfig{}
	}
	oldAudit := cfg.Server.Admin.Audit.Enabled
	oldModules, hadModules := cfg.Modules["audit"], len(cfg.Modules) > 0
	setAudit := func(enabled bool, dbConnect string) {
		cfg.Server.Admin.Audit.Enabled = enabled
		cfg.Modules["audit"] = config.ModuleConfig{DBConnect: dbConnect}
	}
	t.Cleanup(func() {
		cfg.Server.Admin.Audit.Enabled = oldAudit
		if hadModules {
			cfg.Modules["audit"] = oldModules
		} else {
			delete(cfg.Modules, "audit")
		}
	})

	ctx := context.Background()

	// 关闭：门控短路先于连接使用——返回跳过哨兵
	setAudit(false, "")
	assert.ErrorIs(t, migrateBaseline(ctx, nil), database.ErrMigrationSkipped)

	// 开启：三个 Up 对真实连接幂等执行，基线表落库
	setAudit(true, "")
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	require.NoError(t, migrateBaseline(ctx, db))
	require.NoError(t, migrateDomainLogs(ctx, db))
	require.NoError(t, migrateDomainLogsCreatedAtIndex(ctx, db))
	assert.True(t, db.Migrator().HasTable("audit_logs"), "audit_logs 表应存在")
}
