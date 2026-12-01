package account

import (
	"context"
	"testing"

	"github.com/gomooth/utils/userutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/dao"
	"server-api/modules/account/internal/model"
)

// TestUserRoleCompositeUnique user_roles 唯一性按 (genre, user_id) 组合判定——
// 同一角色允许多用户持有（修复前红：单列 genre 唯一 + INSERT IGNORE 静默丢弃
// 第二行）。
func TestUserRoleCompositeUnique(t *testing.T) {
	ctx := context.Background()
	require.NoError(t, migrate(ctx)) // 应用组合索引与遗留单列索引清理

	db, _ := global.Database().Get("platform")
	accountA := "role-idx-test-a@t.com"
	accountB := "role-idx-test-b@t.com"
	cleanup := func() {
		for _, acc := range []string{accountA, accountB} {
			var ids []uint
			db.Unscoped().Model(&model.User{}).Where("account = ?", acc).Pluck("id", &ids)
			if len(ids) > 0 {
				db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserRole{})
				db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserStat{})
				db.Unscoped().Where("id IN ?", ids).Delete(&model.User{})
			}
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	pwdHash, err := userutil.Sum("role-idx-123")
	require.NoError(t, err)
	create := func(acc string) {
		require.NoError(t, dao.NewUser().Create(ctx,
			[]int8{int8(RoleSuper)},
			&model.User{Account: acc, Nickname: "索引测试", Password: pwdHash, State: 1, CheckedGenre: uint8(RoleSuper)},
			&model.UserStat{FromPlatformID: attr.UserFromPlatformAccount},
		))
	}
	create(accountA)
	create(accountB) // 修复前：genre=1 已被占用，角色行被 INSERT IGNORE 静默丢弃

	var cnt int64
	db.Model(&model.UserRole{}).
		Joins("JOIN users ON users.id = user_roles.user_id").
		Where("users.account IN ?", []string{accountA, accountB}).
		Where("user_roles.genre = ?", uint8(RoleSuper)).
		Count(&cnt)
	assert.Equal(t, int64(2), cnt, "两个 RoleSuper 用户应各有一条角色行（组合唯一语义）")
}
