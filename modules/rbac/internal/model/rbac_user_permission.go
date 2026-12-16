package model

import (
	"time"

	"gorm.io/gorm"
)

// RbacUserPermission 用户-权限点直接绑定（账号直授权限：标准角色模型之外的
// 用户级授权扩展，与角色授权取并集、受同一管理边界约束；软引用 user_id 指向
// account 用户、permission_id 指向权限点，授权真相归本表）。
type RbacUserPermission struct {
	ID uint `gorm:"primaryKey"`

	UserID       uint `gorm:"not null;uniqueIndex:uk_rbac_user_permission;comment:用户 id（软引用 account users.id）"`
	PermissionID uint `gorm:"not null;uniqueIndex:uk_rbac_user_permission;comment:权限点 id（软引用 permissions.id）"`

	CreatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	UpdatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	DeletedAt gorm.DeletedAt `gorm:"index"`
}
