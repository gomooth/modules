package model

import (
	"time"

	"gorm.io/gorm"
)

// RolePermission 角色-权限关联（软引用 permission_id，无外键）。
type RolePermission struct {
	ID uint `gorm:"primaryKey"`

	RoleID       uint `gorm:"not null;uniqueIndex:uk_role_permission;comment:角色 id（软引用 roles.id）"`
	PermissionID uint `gorm:"not null;uniqueIndex:uk_role_permission;comment:权限点 id（软引用 permissions.id）"`

	CreatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	UpdatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	DeletedAt gorm.DeletedAt `gorm:"index"`
}
