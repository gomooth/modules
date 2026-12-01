package database

import (
	"fmt"
	"strings"
	"sync"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// patchTimeColumnsMySQL MySQL 系时间列 DDL 层补丁（幂等；TiDB/OceanBase
// MySQL 模式等国产 MySQL 系随本分支生效）：
//   - updated_at 加 `ON UPDATE CURRENT_TIMESTAMP`——gorm 约定（Updates
//     自动维护）只覆盖 gorm 写入路径，DDL 层防御非 gorm 写入（手工 SQL/
//     异构客户端）
//   - created_at/updated_at/deleted_at 三时间列物理移到表末（模型字段序
//     约定=列末，本补丁把存量表列序同步归位）
//
// 列定义与模板约定恒定对齐（gorm tag `not null;default:current_timestamp`
// + dbutil 连接 DisableDatetimePrecision → `datetime NOT NULL DEFAULT
// CURRENT_TIMESTAMP`；deleted_at nullable 无缺省）。单条 ALTER（一次表
// 重建——MySQL MODIFY 为 COPY 算法，启动迁移期一次性完成）。
func patchTimeColumnsMySQL(db *gorm.DB, model any) error {
	s, err := schema.Parse(model, &sync.Map{}, db.NamingStrategy)
	if err != nil {
		return err
	}

	var parts []string
	var afterCol string
	for _, f := range s.Fields {
		if f.DBName == "" {
			continue
		}
		switch f.Name {
		case "CreatedAt":
			parts = append(parts, fmt.Sprintf("MODIFY COLUMN `%s` datetime NOT NULL DEFAULT CURRENT_TIMESTAMP AFTER `%s`", f.DBName, afterCol))
			afterCol = f.DBName
		case "UpdatedAt":
			parts = append(parts, fmt.Sprintf("MODIFY COLUMN `%s` datetime NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP AFTER `%s`", f.DBName, afterCol))
			afterCol = f.DBName
		case "DeletedAt":
			parts = append(parts, fmt.Sprintf("MODIFY COLUMN `%s` datetime NULL DEFAULT NULL AFTER `%s`", f.DBName, afterCol))
			afterCol = f.DBName
		default:
			afterCol = f.DBName
		}
	}
	if len(parts) == 0 {
		return nil
	}

	sql := fmt.Sprintf("ALTER TABLE `%s` %s", s.Table, strings.Join(parts, ", "))
	if err := db.Exec(sql).Error; err != nil {
		return fmt.Errorf("time-columns patch %s failed: %w", s.Table, err)
	}
	return nil
}
