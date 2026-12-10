package permissions

import (
	"context"
	"testing"
	"time"

	"github.com/gomooth/xerror"
	"github.com/stretchr/testify/assert"

	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/ecode"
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

// TestPaginateFilterTypeInvalid 列表 type 过滤值域校验：非法值拒绝并返回业务码（原形态裸错误，无业务码）。
func TestPaginateFilterTypeInvalid(t *testing.T) {
	typeVal := uint8(99)
	_, _, err := new(Service).Paginate(context.Background(), &PaginateRequest{FilterType: &typeVal})
	assert.Error(t, err, "非法权限点类型应拒绝")
	assert.True(t, xerror.IsErrorCode(err, ecode.PermissionTypeInvalid.Code()), "应返回权限点类型非法业务码，got %v", err)
}
