package model

import (
	"time"

	"gorm.io/gorm"

	"server-api/modules/rbac/internal/attr"
)

// Role 角色表（数据驱动角色，替代出厂枚举语义——授权真相归 RBAC）。
type Role struct {
	ID uint `gorm:"primaryKey"`

	Title     string         `gorm:"not null;size:64;uniqueIndex;comment:角色名（唯一，super 为种子超管保留名）"`
	Remark    string         `gorm:"not null;size:255;default:'';comment:备注"`
	State     int8           `gorm:"not null;default:0;comment:状态（1 启用）"`
	DataScope attr.DataScope `gorm:"not null;default:1;comment:数据权限范围（L3 消费，L1 建字段不堵位）"`

	CreatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	UpdatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	DeletedAt gorm.DeletedAt `gorm:"index"`
}
