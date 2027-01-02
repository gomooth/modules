package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/modules/account/internal/attr"
)

func TestRolesDeduplicatesUserRole(t *testing.T) {
	u := User{UserRoles: []*UserRole{{Genre: uint8(attr.RoleUser)}}}
	_, titles, err := u.Roles()
	require.NoError(t, err)
	assert.Equal(t, []string{"user"}, titles)
	assert.Equal(t, []int8{int8(attr.RoleUser)}, u.Genres())
}

// TestRolesKeepsDistinctRoles 去重只合并相同角色：与预置普通用户角色不同的绑定行照常保留。
func TestRolesKeepsDistinctRoles(t *testing.T) {
	u := User{UserRoles: []*UserRole{{Genre: uint8(attr.RoleUser)}, {Genre: uint8(attr.RoleSuper)}}}
	roles, titles, err := u.Roles()
	require.NoError(t, err)
	assert.Equal(t, []string{"user", "super"}, titles)
	assert.Len(t, roles, 2)
	assert.Equal(t, []int8{int8(attr.RoleUser), int8(attr.RoleSuper)}, u.Genres())
}

// TestRolesEmptyBindingsStillErrors 没有绑定行的账号仍报错（预置的普通用户角色不改变「无角色行即不可用」）。
func TestRolesEmptyBindingsStillErrors(t *testing.T) {
	_, _, err := User{}.Roles()
	require.Error(t, err)
}

// TestUserHasRole HasRole 只看绑定的角色行：无角色行为 false，任一角色行命中为 true。
func TestUserHasRole(t *testing.T) {
	super := uint8(attr.RoleSuper)

	assert.False(t, User{}.HasRole(super), "无角色行不持有")
	assert.False(t, User{UserRoles: []*UserRole{{Genre: uint8(attr.RoleUser)}}}.HasRole(super),
		"只有普通用户角色行时不持有超管")
	assert.True(t, User{UserRoles: []*UserRole{{Genre: super}}}.HasRole(super), "仅有超管角色行时持有")
	assert.True(t, User{UserRoles: []*UserRole{{Genre: uint8(attr.RoleUser)}, {Genre: super}}}.HasRole(super),
		"多角色行中任一命中即持有")
}
