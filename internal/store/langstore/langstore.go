// Package langstore 语言包（langs 表）的持久化设施（failedstore 同款纪律）。
//
// 设计要点（shared 层纯度要求）：
//   - gorm 模型不导出：持久化技术封死在本包，shared/lang 契约面零 gorm 泄漏
//   - 收 *gorm.DB 参数而非自取连接：避免「本包 → global → database →
//     database/internal（迁移）→ 本包」的 import 环
//   - 迁移与读写共用同一份模型（MigrateModels），消除与迁移侧的双份定义漂移
//   - Content→zh_HK 列映射在此成为唯一权威（历史遗留的宽表列名）
package langstore

import (
	"context"
	"time"

	"gorm.io/gorm"
)

// Entry 语言包条目（纯数据，无持久化依赖）。
type Entry struct {
	Code    int
	Lang    string
	Content string
}

// lang langs 表模型（不导出；字段定义沿用迁移侧权威版本，含软删）。
type lang struct {
	ID uint `gorm:"primaryKey"`

	Code    int    `gorm:"not null;comment:错误码;uniqueIndex:code"`
	Lang    string `gorm:"column:lang;size:16;comment:语言;uniqueIndex:code"`
	Content string `gorm:"column:zh_HK;size:512;comment:内容"`

	CreatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	UpdatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	DeletedAt gorm.DeletedAt `gorm:"index"`
}

// MigrateModels 返回迁移注册用的模型（供 internal/database 的 AutoMigrate）。
func MigrateModels() []any {
	return []any{&lang{}}
}

// MigrateTables 返回「模型 → 表说明」对（供迁移表注释注册）。
func MigrateTables() map[any]string {
	return map[any]string{
		&lang{}: "语言包",
	}
}

// SaveEntry 写入一条语言包（幂等键：code+lang 由表唯一索引约束）。
func SaveEntry(ctx context.Context, db *gorm.DB, e Entry) error {
	return db.WithContext(ctx).Create(&lang{
		Code:    e.Code,
		Lang:    e.Lang,
		Content: e.Content,
	}).Error
}

// DistinctLangs 单列去重查询支持语言全集（轻量预扫：不拉词条内容），
// 供词条缓存清空前的点名集合发现。软删行与 LoadAll 同口径排除。
func DistinctLangs(ctx context.Context, db *gorm.DB) ([]string, error) {
	var langs []string
	if err := db.WithContext(ctx).
		Model(&lang{}).
		Distinct().
		Pluck("lang", &langs).Error; err != nil {
		return nil, err
	}
	return langs, nil
}

// LoadAll 分页读取全量语言包（页 100 条，内部翻页直至取尽）。
func LoadAll(ctx context.Context, db *gorm.DB) ([]Entry, error) {
	const limit = 100

	out := make([]Entry, 0, 256)
	offset := 0
	for {
		var records []lang
		if err := db.WithContext(ctx).
			Where("code >= ?", 0).
			Order("id ASC").
			Offset(offset).Limit(limit).
			Find(&records).Error; err != nil {
			return nil, err
		}
		if len(records) == 0 {
			return out, nil
		}

		for _, r := range records {
			out = append(out, Entry{Code: r.Code, Lang: r.Lang, Content: r.Content})
		}

		if len(records) < limit {
			return out, nil
		}
		offset += limit
	}
}
