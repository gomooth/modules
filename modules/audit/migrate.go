package audit

import (
	"context"
	"fmt"

	"server-api/internal/config"
	"server-api/internal/database"
	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/audit/internal/dao"
	"server-api/modules/audit/internal/model"
)

// registerMigration 登记模块迁移：表所有权归模块（ 分布式迁移），
// 操作模型即 DDL 权威；迁移禁建外键，索引一律 gorm 自动命名。
func registerMigration() {
	registry.RegisterMigration(migrate)
}

// migrate AutoMigrate 本模块全部表（幂等）。audit 表随启动态门控
// （[server.admin].audit.enabled 缺省关、显式开——求值在迁移执行期即
// 配置解析后，登记期不可读配置）：关 = 不登记不建表（缺省零值即关，
// 全新库不建 audit_logs）；热开仅恢复采集写入、表不补建（写入走丢批
// 路径）。
func migrate(ctx context.Context) error {
	if !config.Current().Server.Admin.Audit.Enabled {
		return nil
	}
	db, err := global.Database().Get(dao.DBName())
	if err != nil {
		return fmt.Errorf("audit migrate: get db failed: %w", err)
	}

	tables := map[any]string{
		&model.AuditLog{}:       "管理端操作审计日志",
		&model.DomainAuditLog{}: "领域审计日志",
		// NOTE: 新表在此登记（模型声明在 internal/model 后追加）
	}
	for table, comment := range tables {
		if err := database.AutoMigrateWithComment(db, table, comment); err != nil {
			return fmt.Errorf("audit migrate %T failed: %w", table, err)
		}
	}
	return nil
}
