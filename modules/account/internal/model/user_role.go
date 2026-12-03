package model

import (
	"time"

	"gorm.io/gorm"
)

type UserRole struct {
	ID uint `gorm:"primaryKey"`

	// 组合唯一 (genre, user_id)：同一角色允许多用户持有
	//（历史单列 uniqueIndex 使每角色全系统仅一用户，
	// 遗留索引由 migrate 幂等清理）
	// 按用户查角色（登录预载、角色差集同步、跨模块角色判断）用不上
	// 首列为 genre 的组合索引，故 user_id 另建普通索引
	//（gorm 自动命名 idx_user_roles_user_id）。
	Genre  uint8 `gorm:"not null;uniqueIndex:uk_genre_user"`
	UserID uint  `gorm:"not null;index;uniqueIndex:uk_genre_user"`

	CreatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	UpdatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	DeletedAt gorm.DeletedAt `gorm:"index"`
}
