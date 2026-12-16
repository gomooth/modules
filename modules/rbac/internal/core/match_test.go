package core

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/model"
)

func apiPerm(method, path string) model.Permission {
	return model.Permission{Type: attr.PermissionTypeAPI, Method: method, Path: path, State: 1}
}

// TestMatchPermission 权限点匹配算法（精确 method+path；权限点
// path 尾缀 /* = 前缀授权；:param 段为单段通配；method 严格区分）。
func TestMatchPermission(t *testing.T) {
	cases := []struct {
		name   string
		perms  []model.Permission
		method string
		path   string
		want   bool
	}{
		{"精确命中", []model.Permission{apiPerm("GET", "/admin/rbac/roles")}, "GET", "/admin/rbac/roles", true},
		{"method 不匹配拒绝", []model.Permission{apiPerm("GET", "/admin/rbac/roles")}, "POST", "/admin/rbac/roles", false},
		{"path 不匹配拒绝", []model.Permission{apiPerm("GET", "/admin/rbac/roles")}, "GET", "/admin/rbac/roles/5", false},
		{"前缀授权命中子路径", []model.Permission{apiPerm("GET", "/admin/rbac/users/*")}, "GET", "/admin/rbac/users/101", true},
		{"前缀授权命中多级子路径", []model.Permission{apiPerm("GET", "/admin/rbac/users/*")}, "GET", "/admin/rbac/users/101/profile", true},
		{"前缀授权不越界", []model.Permission{apiPerm("GET", "/admin/rbac/users/*")}, "GET", "/admin/rbac/usersx/101", false},
		{"参数段通配命中", []model.Permission{apiPerm("PUT", "/admin/rbac/roles/:id")}, "PUT", "/admin/rbac/roles/5", true},
		{"参数段通配不吞多段", []model.Permission{apiPerm("PUT", "/admin/rbac/roles/:id")}, "PUT", "/admin/rbac/roles/5/extra", false},
		{"参数段+前缀组合", []model.Permission{apiPerm("GET", "/admin/rbac/roles/:id/authorization")}, "GET", "/admin/rbac/roles/7/authorization", true},
		{"空权限集拒绝", nil, "GET", "/admin/rbac/roles", false},
		{"停用权限点不参与", []model.Permission{{Type: attr.PermissionTypeAPI, Method: "GET", Path: "/admin/rbac/roles", State: 0}}, "GET", "/admin/rbac/roles", false},
		{"非 API 点不参与", []model.Permission{{Type: attr.PermissionTypeMenu, Method: "GET", Path: "/admin/rbac/roles", State: 1}}, "GET", "/admin/rbac/roles", false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := MatchPermission(c.perms, c.method, c.path)
			assert.Equal(t, c.want, got)
		})
	}
}
