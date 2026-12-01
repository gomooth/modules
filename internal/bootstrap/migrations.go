package bootstrap

import (
	"context"
	"fmt"

	"server-api/internal/database"
	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/internal/store/failedstore"
	"server-api/internal/store/langstore"
)

// registerPlatformMigrations 登记平台设施的迁移（表所有权归各 store；
// bootstrap 作为平台组合点转手注册——store 保持 gorm-only 叶子纪律，
// 避免 store → registry → gin 的耦合与潜在 import 环）。
// audit_logs 表已随审计模块化迁入 modules/audit（登记与门控在该模块
// migrate.go；本函数仅剩平台自有 store 的恒登记）。
func registerPlatformMigrations() {
	for _, tables := range platformMigrateTables() {
		registry.RegisterMigration(func(_ context.Context) error {
			return migratePlatformTables(tables)
		})
	}
}

// platformMigrateTables 平台迁移表集（门控可测抽取）：failedstore/langstore
// 恒登记。audit_logs 表所有权已迁 audit 模块（modules/audit/migrate.go，
// [server.admin].audit.enabled 启动态门控同语义随迁）。
func platformMigrateTables() []map[any]string {
	return []map[any]string{
		failedstore.MigrateTables(),
		langstore.MigrateTables(),
	}
}

// migratePlatformTables 执行一组「模型 → 表说明」的 AutoMigrate。
func migratePlatformTables(tables map[any]string) error {
	db, err := global.Database().Get("platform")
	if err != nil {
		return fmt.Errorf("platform migrate: get db failed: %w", err)
	}
	for table, comment := range tables {
		if err := database.AutoMigrateWithComment(db, table, comment); err != nil {
			return fmt.Errorf("platform migrate %T failed: %w", table, err)
		}
	}
	return nil
}
