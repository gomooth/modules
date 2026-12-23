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
//     异构客户端）与 gorm 跳过 updated_at 的写法（UpdateColumns 等）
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

// reserveAutoIncrementMySQL 空表自增起点抬到 2（种子管理员以固定主键 1 落库，
// id 1 保留）。仅空表执行——存量表的自增水位不回拨；带显式主键的种子行
// 落库后 InnoDB 会把水位自动推到 max+1，无需额外对齐。
func reserveAutoIncrementMySQL(db *gorm.DB, model any) error {
	s, err := schema.Parse(model, &sync.Map{}, db.NamingStrategy)
	if err != nil {
		return err
	}
	pk := s.PrioritizedPrimaryField
	if pk == nil || pk.DBName == "" || !pk.AutoIncrement {
		return nil
	}

	var count int64
	if err := db.Table(s.Table).Count(&count).Error; err != nil {
		return fmt.Errorf("reserve first id %s failed: %w", s.Table, err)
	}
	if count > 0 {
		return nil
	}
	if err := db.Exec(fmt.Sprintf("ALTER TABLE `%s` AUTO_INCREMENT = 2", s.Table)).Error; err != nil {
		return fmt.Errorf("reserve first id %s failed: %w", s.Table, err)
	}
	return nil
}
