package model

import (
	"time"

	"gorm.io/gorm"
)

// Department 部门树（邻接表——dao 全表拉取+内存建树；主部门语义应用层保证）。
type Department struct {
	ID uint `gorm:"primaryKey"`

	ParentID uint   `gorm:"not null;default:0;index;comment:父部门 id（0=根）"`
	Title    string `gorm:"not null;size:64;comment:部门名"`
	Sort     int    `gorm:"not null;default:0;comment:同级排序"`
	State    int8   `gorm:"not null;default:0;comment:状态（1 启用）"`

	CreatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	UpdatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	DeletedAt gorm.DeletedAt `gorm:"index"`
}

// UserDepartment 用户-部门绑定（一人多部门；is_primary 主部门唯一由应用层保证）。
type UserDepartment struct {
	ID uint `gorm:"primaryKey"`

	UserID       uint `gorm:"not null;uniqueIndex:uk_user_dept;comment:用户 id（软引用 account users.id）"`
	DepartmentID uint `gorm:"not null;uniqueIndex:uk_user_dept;comment:部门 id（软引用 departments.id）"`
	IsPrimary    bool `gorm:"not null;default:false;comment:主部门"`

	CreatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	UpdatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	DeletedAt gorm.DeletedAt `gorm:"index"`
}

// RoleDepartment 角色自定义部门集（data_scope=自定义策略配套，）。
type RoleDepartment struct {
	ID uint `gorm:"primaryKey"`

	RoleID       uint `gorm:"not null;uniqueIndex:uk_role_dept;comment:角色 id（软引用 roles.id）"`
	DepartmentID uint `gorm:"not null;uniqueIndex:uk_role_dept;comment:部门 id（软引用 departments.id）"`

	CreatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	UpdatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	DeletedAt gorm.DeletedAt `gorm:"index"`
}
