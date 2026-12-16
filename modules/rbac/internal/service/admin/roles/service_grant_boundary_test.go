package roles

import (
	"context"
	"testing"

	"github.com/gomooth/xerror"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
)

// ensureSuperRole 保留角色 super 就位且启用（幂等）。
func ensureSuperRole(t *testing.T) *model.Role {
	t.Helper()
	db, _ := global.Database().Get(dao.DBName())
	super := &model.Role{Title: core.RoleSuper, State: 1, DataScope: 1}
	require.NoError(t, db.Where("title = ?", core.RoleSuper).
		Assign(model.Role{State: 1, DataScope: 1}).FirstOrCreate(super).Error)
	return super
}

// bindSuper 给用户绑定 super（幂等，只认有效绑定）。
func bindSuper(t *testing.T, userID uint) *model.Role {
	t.Helper()
	super := ensureSuperRole(t)
	_, err := dao.NewRbacUserRole().BindFirstOrCreate(context.Background(), userID, super.ID)
	require.NoError(t, err)
	return super
}

// assertServiceCode 断言 service 返回指定业务码。
func assertServiceCode(t *testing.T, err error, code int) {
	t.Helper()
	require.Error(t, err)
	assert.True(t, xerror.IsErrorCode(err, code), "应返回业务码 %d，got %v", code, err)
}

// TestReplaceUserRolesTxRecheckClosesTOCTOU 预检与事务之间的窗口：预检放行
// 后、事务执行前操作者失去所授角色 → 事务内复查拒绝、零变更。
func TestReplaceUserRolesTxRecheckClosesTOCTOU(t *testing.T) {
	setupRoles(t)
	ensureSuperRole(t)
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())

	// 操作者 601：非 super，持 high；目标 602：无绑定。请求把 high 授予 602——
	// 预检时 high 在操作者持有集内，放行。
	high, err := new(Service).Create(ctx, &CreateRequest{Title: "svc-roles-high", State: 1, DataScope: 1})
	require.NoError(t, err)
	require.NoError(t, dao.NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{{UserID: 601, RoleID: high.ID}}))

	// 窗口注入：预检通过后、事务执行前，操作者的 high 绑定被收回
	beforeReplaceUserRolesTxHook = func() {
		require.NoError(t, db.Where("user_id = ? AND role_id = ?", 601, high.ID).
			Delete(&model.RbacUserRole{}).Error)
	}
	t.Cleanup(func() { beforeReplaceUserRolesTxHook = nil })

	err = new(Service).ReplaceUserRoles(ctx, 601, 602, []uint{high.ID})
	assertServiceCode(t, err, ecode.RoleGrantExceedsActor.Code())

	var cnt int64
	require.NoError(t, db.Model(&model.RbacUserRole{}).Where("user_id = ?", 602).Count(&cnt).Error)
	assert.Zero(t, cnt, "拒绝时零变更")
}

// TestReplaceUserRolesPrecheckSameRuleOrder 预检与事务守卫同一规则序，不进
// 事务即拒：最后持有人（101022）→ 授 super 资格（101024）→ 自摘 super
// （101023）→ 授予范围（101026）；规则序靠前的先判，被拒时零变更。
func TestReplaceUserRolesPrecheckSameRuleOrder(t *testing.T) {
	setupRoles(t)
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	super := bindSuper(t, 603) // 操作者 603=super 持有人（先用例内另一位持有人在，后清掉）
	bindSuper(t, 604)
	low, err := new(Service).Create(ctx, &CreateRequest{Title: "svc-roles-low", State: 1, DataScope: 1})
	require.NoError(t, err)
	require.NoError(t, dao.NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{{UserID: 601, RoleID: low.ID}}))
	svc := new(Service)

	// 非 super 601 给 602 授 super：授 super 资格拒绝先于范围拒绝
	assertServiceCode(t, svc.ReplaceUserRoles(ctx, 601, 602, []uint{super.ID, low.ID}),
		ecode.RoleSuperPrivilegeRequired.Code())
	// 非 super 601 给 super 持有人 603 追加自己持有的角色：仍拒
	assertServiceCode(t, svc.ReplaceUserRoles(ctx, 601, 603, []uint{super.ID, low.ID}),
		ecode.RoleSuperPrivilegeRequired.Code())
	// 非 super 601 给 super 持有人 603 摘 super（唯一持有人场景之外）：仍拒
	assertServiceCode(t, svc.ReplaceUserRoles(ctx, 601, 603, []uint{low.ID}),
		ecode.RoleSuperPrivilegeRequired.Code())
	// 非 super 601 给 602 授未持有角色：范围拒绝
	assertServiceCode(t, svc.ReplaceUserRoles(ctx, 601, 602, []uint{99999}),
		ecode.RoleGrantExceedsActor.Code())

	// 持有人 603 给自己摘 super：另有持有人 604 → 自摘拒绝 101023
	assertServiceCode(t, svc.ReplaceUserRoles(ctx, 603, 603, []uint{low.ID}),
		ecode.RoleSelfSuperRevokeDenied.Code())

	// 清掉 604 后 603 成唯一持有人：同一请求改判最后持有人 101022
	// （规则序靠前，不被自摘拒绝抢占）
	require.NoError(t, db.Where("user_id = ?", 604).Delete(&model.RbacUserRole{}).Error)
	assertServiceCode(t, svc.ReplaceUserRoles(ctx, 603, 603, []uint{low.ID}),
		ecode.SuperHolderProtected.Code())

	// 零变更：602 无绑定、603 仍持 super、601 仍持 low
	var cnt int64
	require.NoError(t, db.Model(&model.RbacUserRole{}).Where("user_id = ?", 602).Count(&cnt).Error)
	assert.Zero(t, cnt)
	ids, err := dao.NewRbacUserRole().RoleIDsOfUser(ctx, 603)
	require.NoError(t, err)
	assert.Equal(t, []uint{super.ID}, ids)
	ids, err = dao.NewRbacUserRole().RoleIDsOfUser(ctx, 601)
	require.NoError(t, err)
	assert.Equal(t, []uint{low.ID}, ids)
}
