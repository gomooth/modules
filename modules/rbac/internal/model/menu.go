package model

import (
	"time"

	"gorm.io/gorm"

	"server-api/modules/rbac/internal/attr"
)

// Menu 菜单树节点（前端动态路由数据源）：目录/菜单/按钮三级；Path=前端
// 路由（按钮级空）；PermissionID 软引用 permissions.id（页面入口权限点——
// 页面菜单的入口 API 点，归属随页面不可改）。
type Menu struct {
	ID uint `gorm:"primaryKey"`

	ParentID     uint          `gorm:"not null;default:0;index;comment:父菜单 id（0=根）"`
	Title        string        `gorm:"not null;size:64;comment:显示名"`
	Type         attr.MenuType `gorm:"not null;default:1;comment:菜单类型"`
	Path         string        `gorm:"not null;size:255;default:'';comment:前端路由"`
	PermissionID uint          `gorm:"not null;default:0;comment:页面入口权限点 id（软引用，0=无）"`
	Sort         int           `gorm:"not null;default:0;comment:同级排序"`
	Hidden       bool          `gorm:"not null;default:false;comment:隐藏（仍授权）"`
	State        int8          `gorm:"not null;default:0;comment:状态（1 启用）"`

	CreatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	UpdatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	DeletedAt gorm.DeletedAt `gorm:"index"`
}

// RoleMenu 角色-菜单绑定（软引用两 id）。
type RoleMenu struct {
	ID uint `gorm:"primaryKey"`

	RoleID uint `gorm:"not null;uniqueIndex:uk_role_menu;comment:角色 id（软引用 roles.id）"`
	MenuID uint `gorm:"not null;uniqueIndex:uk_role_menu;comment:菜单 id（软引用 menus.id）"`

	CreatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	UpdatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	DeletedAt gorm.DeletedAt `gorm:"index"`
}
