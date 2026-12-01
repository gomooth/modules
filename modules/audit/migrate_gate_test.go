package audit

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/modules/audit/internal/dao"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// TestMigrateEnabledGate 迁移门控（enabled 缺省关、显式开）：判别面取连接
// 求值顺序——门控先于取连接（enabled=false 时对不存在连接名也静默 nil；
// enabled=true 才到达取连接，ghost 连接名报错点名）。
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

	// 缺省关：ghost 连接名也静默通过（门控短路先于取连接）
	setAudit(false, "audit-ghost-conn")
	assert.NoError(t, migrate(ctx))

	// 显式开：到达取连接，ghost 连接名报错点名（证明门放行）
	setAudit(true, "audit-ghost-conn")
	err := migrate(ctx)
	require.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "get db failed"), "应报取连接失败: %v", err)

	// 显式开 + 真实连接：建表幂等成功
	setAudit(true, "")
	assert.NoError(t, migrate(ctx))
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	assert.True(t, db.Migrator().HasTable("audit_logs"), "audit_logs 表应存在")
}
