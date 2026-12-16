package rbac

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/rbac/internal/dao"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// TestRbacMigrationRegisteredAndRunnable 验证模块迁移钩子：
// Register() 登记迁移（表所有权归模块， 分布式迁移），
// 钩子对既有库幂等执行、四表可查。
func TestRbacMigrationRegisteredAndRunnable(t *testing.T) {
	Module.Register()

	migrations := registry.Migrations()
	require.NotEmpty(t, migrations, "Register 应登记迁移钩子")

	// 幂等执行全部迁移钩子（测试库已有表，AutoMigrate 为幂等操作）
	for _, fn := range migrations {
		require.NoError(t, fn(context.Background()))
	}

	// 迁移后 rbac 十表可查（rbac_user_roles 异名消歧——account 的
	// user_roles 已占用同名；增菜单/部门五表；用户-权限点直授表）
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)

	for _, table := range []string{"roles", "permissions", "role_permissions", "rbac_user_roles", "rbac_user_permissions", "menus", "role_menus", "departments", "user_departments", "role_departments"} {
		var cnt int64
		require.NoError(t, db.Table(table).Count(&cnt).Error, "表 %s 应存在", table)
		assert.GreaterOrEqual(t, cnt, int64(0))
	}
}
