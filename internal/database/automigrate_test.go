package database

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// 迁移禁外键：模板规则「禁止外键约束，引用外部表 id 做软约束」。
// 模型关联（has-many foreignKey tag）不得让迁移器生成 FOREIGN KEY 约束。

type fkParent struct {
	ID    uint      `gorm:"primaryKey"`
	Items []fkChild `gorm:"foreignKey:ParentID"`
}

type fkChild struct {
	ID       uint `gorm:"primaryKey"`
	ParentID uint
}

// TestAutoMigrateSkipsForeignKey 迁移入口应禁用关联外键创建：
// AutoMigrateWithComment 对带 has-many 关联的模型组，
// 从表不得生成 FOREIGN KEY 约束（sqlite: PRAGMA foreign_key_list 为空）。
func TestAutoMigrateSkipsForeignKey(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/fk.db"), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	require.NoError(t, err)

	require.NoError(t, AutoMigrateWithComment(db, &fkParent{}, "父表"), "主表迁移")
	require.NoError(t, AutoMigrateWithComment(db, &fkChild{}, "子表"), "子表迁移")

	var fks []map[string]any
	require.NoError(t, db.Raw("PRAGMA foreign_key_list(fk_children)").Scan(&fks).Error)
	assert.Empty(t, fks, "迁移不得生成外键约束（关联仅存 id 软引用），实际: %v", fks)
}
