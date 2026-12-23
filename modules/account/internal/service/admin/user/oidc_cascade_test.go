package user

import (
	"context"
	"testing"

	"github.com/gomooth/xerror"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/dao"
	moecode "server-api/modules/account/internal/ecode"
	"server-api/modules/account/internal/helper"
	"server-api/modules/account/internal/model"
	sharedaudit "server-api/shared/audit"
)

// TestUserDeleteCascadeOIDCAndArchivedAccountConflict 管理端删号的 OIDC 级联与
// 账号名占位（软删同事务级联软删该用户的 OIDC 绑定行，不留
// 「用户已删、绑定残留」——残留绑定会阻断同外部身份的自动建号）：
// 删号后 users 与 oidc_account_binds 均软删、管理端封禁标记即时落键（踢下线）；
// 账号名不随软删释放（users.account 唯一索引跨软删行）——同账号重建与改名撞上
// 一律按账号名占位拒绝（11018 UserAccountArchived）。
func TestUserDeleteCascadeOIDCAndArchivedAccountConflict(t *testing.T) {
	setupDB(t) // 自带 miniredis 顶替管理端会话客户端（封禁标记存取隔离在进程内）

	// 操作者取不撞自增段的显式大号：id=1 是 setup 种子占位的保留账号（恒超管），
	// 操作者与种子同号会隐式耦合种子时序（保留账号缺席时 seed 落 id 1，删号先撞
	// 超管保护/自操作防线）；本用例删的是普通用户，操作者无需超管身份
	ctx := sharedaudit.WithActor(context.Background(), sharedaudit.Actor{UserID: 999999, Account: "actor"})
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	svc := new(Service)

	// 级联与占位共用同一账号：删号后同账号重建、改名两处对照
	const account = "cascade-del@t.com"
	uid := seedDeleteUser(t, account, int8(attr.RoleUser))

	// 绑定行随用例硬清（RemoveUserByAccountForTest 只清 users/user_roles/user_stats
	// 三表，OIDC 绑定不在其列——防 -count=2 复跑与失败残留堆积）
	removeBindsOfUserForTest(t, db, uid)
	t.Cleanup(func() { removeBindsOfUserForTest(t, db, uid) })

	// 绑定行（provider_id 软引用不建身份源行）
	require.NoError(t, dao.NewOIDCAccountBind().Create(ctx, &model.OIDCAccountBind{
		ProviderID: 991, UserID: uid, Subject: "sub-cascade-" + account,
	}))

	require.NoError(t, svc.Delete(ctx, uid))

	// users 与 oidc_account_binds 均已软删
	var urow model.User
	require.NoError(t, db.Unscoped().Where("account = ?", account).First(&urow).Error)
	assert.True(t, urow.DeletedAt.Valid, "users 行应已软删")
	var binds []*model.OIDCAccountBind
	require.NoError(t, db.Unscoped().Where("user_id = ?", uid).Find(&binds).Error)
	require.Len(t, binds, 1)
	assert.True(t, binds[0].DeletedAt.Valid, "oidc_account_binds 行应级联软删")

	// 管理端封禁标记已落键（即时踢下线）
	assert.True(t, helper.IsAdminUserBlocked(ctx, uid), "删除后应写管理端短期封禁键")

	// 同名建号撞已删行 → 11018
	_, err = svc.Create(ctx, &CreateRequest{
		Account: account, Password: "pass-123456", Nickname: "复用已删",
		Genres: []int8{int8(attr.RoleUser)},
	})
	assert.True(t, xerror.IsXCode(err, moecode.UserAccountArchived), "Create 撞已删账号名应拒绝 11018，实际: %v", err)

	// 另一用户改名撞已删账号名 → 11018
	const other = "cascade-other@t.com"
	otherID := seedDeleteUser(t, other, int8(attr.RoleUser))
	_, err = svc.Modify(ctx, otherID, &ModifyRequest{
		Account: account, Nickname: "改名撞已删", State: 1,
		Genres: []int8{int8(attr.RoleUser)},
	})
	assert.True(t, xerror.IsXCode(err, moecode.UserAccountArchived), "改名撞已删账号名应拒绝 11018，实际: %v", err)
}

// removeBindsOfUserForTest 硬删指定用户的 OIDC 绑定行（含软删行）。
func removeBindsOfUserForTest(t *testing.T, db *gorm.DB, userID uint) {
	t.Helper()
	require.NoError(t, db.Unscoped().Where("user_id = ?", userID).Delete(&model.OIDCAccountBind{}).Error)
}
