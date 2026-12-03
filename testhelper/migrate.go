package testhelper

import (
	"fmt"

	"gorm.io/gorm"

	"server-api/internal/database"
)

// MigrateTablesForTest 经生产迁移入口（database.AutoMigrateWithComment）建
// 「模型 → 表说明」表集，任一张失败即包装返回错误（不吞）。
// 依赖数据库的用例自建表须经生产迁移入口——直接调用 db.AutoMigrate 会让
// 迁移入口在某种方言上的缺陷在测试上不可见。
func MigrateTablesForTest(db *gorm.DB, tables map[any]string) error {
	for table, comment := range tables {
		if err := database.AutoMigrateWithComment(db, table, comment); err != nil {
			return fmt.Errorf("migrate %T for test failed: %w", table, err)
		}
	}
	return nil
}
