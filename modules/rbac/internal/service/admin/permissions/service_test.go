package permissions

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/model"
)

// TestToEntity 转换函数行为固化（显式转换全字段清单）。
func TestToEntity(t *testing.T) {
	ts := time.Date(2026, 12, 1, 10, 30, 0, 0, time.Local)
	p := &model.Permission{
		ID: 9, Type: attr.PermissionType(1), Title: "用户列表",
		Method: "GET", Path: "/admin/account/users", State: 1,
		CreatedAt: ts, UpdatedAt: ts,
	}

	e := toEntity(p)
	assert.Equal(t, uint(9), e.ID)
	assert.Equal(t, "2026-12-01 10:30:00", e.CreatedTime)
	assert.Equal(t, "2026-12-01 10:30:00", e.UpdatedTime)
	assert.Equal(t, uint8(1), e.Type)
	assert.Equal(t, "用户列表", e.Title)
	assert.Equal(t, "GET", e.Method)
	assert.Equal(t, "/admin/account/users", e.Path)
	assert.Equal(t, int8(1), e.State)
}
