package attr

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewRole(t *testing.T) {
	u, e := NewRole("user")
	assert.Equal(t, u, RoleUser)
	assert.Nil(t, e)
}

// TestRoleGenreZeroIsUser 零值即普通用户（genre 0=RoleUser 合法角色）：
// 管理端建改链放行 0 的语义基线（曾经被当「未选」哨兵过滤）。
func TestRoleGenreZeroIsUser(t *testing.T) {
	assert.EqualValues(t, 0, RoleUser, "RoleUser 零值即用户角色（非哨兵）")
	assert.EqualValues(t, 1, RoleSuper)

	// 双向对拍
	r, err := NewRoleFromGenre(0)
	require.NoError(t, err)
	assert.Equal(t, "user", r.String(), "genre 0 → user")
	r, err = NewRoleFromGenre(1)
	require.NoError(t, err)
	assert.Equal(t, "super", r.String())

	// 名称 → 角色
	role, err := NewRole("user")
	require.NoError(t, err)
	assert.EqualValues(t, 0, role.(Role))
	role, err = NewRole("super")
	require.NoError(t, err)
	assert.EqualValues(t, 1, role.(Role))

	_, err = NewRole("editor")
	assert.Error(t, err, "未知角色名应报错（facade fail-secure 同源语义）")
	_, err = NewRoleFromGenre(2)
	assert.Error(t, err, "越界 genre 应报错")
}
