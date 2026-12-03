package database

import (
	"fmt"
	"sync"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// reserveAutoIncrementSQLite 空表自增起点抬到 2（种子管理员以固定主键 1 落库，
// id 1 保留）。sqlite 自增从 sqlite_sequence.seq + 1 取值，seq 行在首次插入后
// 才出现，故补行（仅缺失时插 1）与抬水位（只抬不降，存量库重复迁移不回退）
// 两步各一句。
func reserveAutoIncrementSQLite(db *gorm.DB, model any) error {
	s, err := schema.Parse(model, &sync.Map{}, db.NamingStrategy)
	if err != nil {
		return err
	}
	pk := s.PrioritizedPrimaryField
	if pk == nil || pk.DBName == "" || !pk.AutoIncrement {
		return nil
	}

	if err := db.Exec(
		"INSERT INTO sqlite_sequence(name, seq) SELECT ?, 1 WHERE NOT EXISTS (SELECT 1 FROM sqlite_sequence WHERE name = ?)",
		s.Table, s.Table,
	).Error; err != nil {
		return fmt.Errorf("reserve first id %s failed: %w", s.Table, err)
	}
	if err := db.Exec(
		"UPDATE sqlite_sequence SET seq = MAX(seq, 1) WHERE name = ?", s.Table,
	).Error; err != nil {
		return fmt.Errorf("reserve first id %s failed: %w", s.Table, err)
	}
	return nil
}
