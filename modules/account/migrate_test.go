package account

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/internal/registry"
)

// TestAccountMigrationRegisteredAndRunnable 验证模块迁移钩子：
// Register() 登记迁移（表所有权归模块， 分布式迁移），
// 钩子对既有库幂等执行、表可查。
func TestAccountMigrationRegisteredAndRunnable(t *testing.T) {
	Module.Register()

	migrations := registry.Migrations()
	require.NotEmpty(t, migrations, "Register 应登记迁移钩子")

	// 幂等执行全部迁移钩子（测试库已有表，AutoMigrate 为幂等操作）
	for _, fn := range migrations {
		require.NoError(t, fn(context.Background()))
	}

	// 迁移后核心表可查
	db, err := global.Database().Get("platform")
	require.NoError(t, err)

	for _, table := range []string{"users", "user_roles", "user_stats", "open_apps", "oidc_providers", "oidc_account_binds"} {
		var cnt int64
		require.NoError(t, db.Table(table).Count(&cnt).Error, "表 %s 应存在", table)
		assert.GreaterOrEqual(t, cnt, int64(0))
	}
}
