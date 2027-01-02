// audit 模块具名版本化迁移（forward-only：每条仅在账本 schema_migrations 无
// 记录时执行一次）。0001 已应用的库不再执行——新表/索引一律追加新编号，不得
// 回填基线。门控取 [server.admin].audit.enabled（缺省关、显式开），求值在
// 迁移执行期（配置解析后）：关闭态各 Up 返回 database.ErrMigrationSkipped
// 跳过哨兵——执行器回滚、不记账、不报错，开启后重启补建。

package audit

import (
	"context"
	"log/slog"

	"gorm.io/gorm"

	"server-api/internal/config"
	"server-api/internal/database"
	"server-api/internal/registry"
	"server-api/modules/audit/internal/dao"
	"server-api/modules/audit/internal/model"
)

// registerMigration 登记模块具名迁移（三条，登记顺序即执行顺序）：表所有权归
// 模块（分布式迁移），操作模型即 DDL 权威；迁移禁建外键，索引一律 gorm 自动
// 命名。登记错误（仅重名可能）不中断装配：告警点名迁移名后继续。
func registerMigration() {
	for _, m := range []registry.Migration{
		{
			Name:      "0001_audit_baseline",
			Up:        migrateBaseline,
			DBConnect: dao.DBName,
			Checksum:  "0.5.6",
		},
		{
			Name:      "0002_audit_domain_logs",
			Up:        migrateDomainLogs,
			DBConnect: dao.DBName,
			Checksum:  "0.5.6",
		},
		{
			Name:      "0003_audit_domain_created_at_index",
			Up:        migrateDomainLogsCreatedAtIndex,
			DBConnect: dao.DBName,
			Checksum:  "0.5.6",
		},

		// NOTE: 新迁移在此登记（新表/索引一律追加新编号，不回填既有迁移）

	} {
		if err := registry.RegisterMigrationVersioned(m); err != nil {
			slog.Warn("audit migration registration failed", "migration", m.Name, "err", err)
		}
	}
}

// migrateBaseline 0001 基线：管理端操作审计表 audit_logs（AutoMigrate 幂等，
// 已存在即不动）。启用门控先于连接使用：关闭态返回跳过哨兵，db 尚未被触及。
func migrateBaseline(_ context.Context, db *gorm.DB) error {
	if !config.Current().Server.Admin.Audit.Enabled {
		return database.ErrMigrationSkipped
	}
	return database.AutoMigrateWithComment(db, &model.AuditLog{}, "管理端操作审计日志")
}

// migrateDomainLogs 0002：领域审计日志表 domain_audit_logs（模型即 DDL 权威，
// 各模块经 shared/audit.Emit 发出的事件由本模块消费者落库，行只增不改）。
func migrateDomainLogs(_ context.Context, db *gorm.DB) error {
	if !config.Current().Server.Admin.Audit.Enabled {
		return database.ErrMigrationSkipped
	}
	return database.AutoMigrateWithComment(db, &model.DomainAuditLog{}, "领域审计日志")
}

// migrateDomainLogsCreatedAtIndex 0003：领域审计日志 created_at 索引（时间范围
// 检索走索引）。索引声明随模型进 AutoMigrate——新库 0002 一步到位、本条幂等
// 空跑；模型再演进时 0002 已记账本不重跑，索引/表变更按本条形态追加新编号。
func migrateDomainLogsCreatedAtIndex(_ context.Context, db *gorm.DB) error {
	if !config.Current().Server.Admin.Audit.Enabled {
		return database.ErrMigrationSkipped
	}
	return database.AutoMigrateWithComment(db, &model.DomainAuditLog{}, "领域审计日志")
}
