package model

import (
	"time"

	"gorm.io/gorm"

	"server-api/modules/rbac/internal/attr"
)

// Permission 权限点表：API 点=method+path（path 尾缀 /* 表示前缀授权，
// :param 段为单段通配）；type 维度可扩（L2 菜单/L3 数据/L4 演进位）。
type Permission struct {
	ID uint `gorm:"primaryKey"`

	Type   attr.PermissionType `gorm:"not null;default:1;comment:权限点类型"`
	Title  string              `gorm:"not null;size:128;default:'';comment:显示名"`
	Method string              `gorm:"not null;size:16;default:'';comment:HTTP 方法（API 点）;index:idx_permissions_method_path,priority:1"`
	Path   string              `gorm:"not null;size:255;default:'';comment:路由路径（API 点，含 :param 注册形态）;index:idx_permissions_method_path,priority:2,length:170"`
	State  int8                `gorm:"not null;default:0;comment:状态（1 启用）"`
	MenuID *uint               `gorm:"index;comment:归属菜单 id（NULL=系统未解析，0=钉为未归属，>0=归属；软引用）"`

	CreatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	UpdatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	DeletedAt gorm.DeletedAt `gorm:"index"`
}

// APIPoint API 权限点唯一业务键（method+path 定位，sync 命令 upsert 依据）。
func (p Permission) APIPoint() (string, bool) {
	if p.Type != attr.PermissionTypeAPI {
		return "", false
	}
	return p.Method + " " + p.Path, true
}
