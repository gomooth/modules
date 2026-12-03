package dao

// 测试专用支持（非 _test 文件形态供跨包测试调用，生产禁止调用）。

import (
	"server-api/internal/database"
	"server-api/internal/global"
	"server-api/modules/audit/internal/model"
)

// SetupAuditTablesForTest audit 全表经生产迁移入口自建（幂等）。
// 表说明对齐模块 migrate.go，漂移即测试红自暴露。
func SetupAuditTablesForTest() error {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return err
	}
	return database.AutoMigrateWithComment(db, &model.AuditLog{}, "管理端操作审计日志")
}
