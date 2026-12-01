package model

import (
	"time"

	"gorm.io/gorm"
)

type UserRole struct {
	ID        uint           `gorm:"primaryKey"`
	CreatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	UpdatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	DeletedAt gorm.DeletedAt `gorm:"index"`

	// 组合唯一 (genre, user_id)：同一角色允许多用户持有
	//（历史单列 uniqueIndex 使每角色全系统仅一用户，
	// 遗留索引由 migrate 幂等清理）
	Genre  uint8 `gorm:"not null;uniqueIndex:uk_genre_user"`
	UserID uint  `gorm:"not null;uniqueIndex:uk_genre_user"`
}
