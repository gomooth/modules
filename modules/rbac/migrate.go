package rbac

import (
	"context"
	"fmt"

	"server-api/internal/database"
	"server-api/internal/global"
	"server-api/internal/registry"

	// "server-api/modules/rbac/internal/model" // NOTE: 登记首个表后解开此 import
	"server-api/modules/rbac/internal/dao"
)

// registerMigration 登记模块迁移：表所有权归模块（ 分布式迁移），
// 操作模型即 DDL 权威；迁移禁建外键，索引一律 gorm 自动命名。
func registerMigration() {
	registry.RegisterMigration(migrate)
}

// migrate AutoMigrate 本模块全部表（幂等）。
func migrate(ctx context.Context) error {
	db, err := global.Database().Get(dao.DBName())
	if err != nil {
		return fmt.Errorf("rbac migrate: get db failed: %w", err)
	}

	tables := map[any]string{
		// NOTE: 新表在此登记（模型声明在 internal/model 后追加）
	}
	for table, comment := range tables {
		if err := database.AutoMigrateWithComment(db, table, comment); err != nil {
			return fmt.Errorf("rbac migrate %T failed: %w", table, err)
		}
	}
	return nil
}
