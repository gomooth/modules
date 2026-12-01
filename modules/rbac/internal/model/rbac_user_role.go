package model

import (
	"time"

	"gorm.io/gorm"
)

// RbacUserRole 用户-角色绑定（表名异名消歧——account 的 user_roles 已占用；
// 软引用 user_id 指向 account 用户，授权真相归本表）。
type RbacUserRole struct {
	ID uint `gorm:"primaryKey"`

	UserID uint `gorm:"not null;uniqueIndex:uk_user_role;comment:用户 id（软引用 account users.id）"`
	RoleID uint `gorm:"not null;uniqueIndex:uk_user_role;comment:角色 id（软引用 roles.id）"`

	CreatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	UpdatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	DeletedAt gorm.DeletedAt `gorm:"index"`
}
