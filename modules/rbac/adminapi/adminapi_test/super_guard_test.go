package adminapitest

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/account"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
)

// superID 取保留角色 super 的 id（守卫链种子必建）。
func superID(t *testing.T) uint {
	t.Helper()
	super, err := dao.NewRole().FirstByTitle(context.Background(), core.RoleSuper)
	require.NoError(t, err, "守卫链种子应已建 super 角色")
	return super.ID
}

// createRole 直接建一个启用角色（换绑用例的替换目标）。
func createRole(t *testing.T, title string) uint {
	t.Helper()
	r := &model.Role{Title: title, State: 1}
	require.NoError(t, dao.NewRole().Create(context.Background(), r))
	return r.ID
}

// ensureAccountUsers account facade 换替身（换绑控制器经 UserBriefs 校验
// 目标用户存在；存在性只看 id 集合，不落账号侧表）。
func ensureAccountUsers(t *testing.T, userIDs ...uint) {
	t.Helper()
	orig := account.Facade
	briefs := make([]account.UserBrief, 0, len(userIDs))
	for _, uid := range userIDs {
		briefs = append(briefs, account.UserBrief{ID: int64(uid)})
	}
	account.Facade = userBriefsStub{briefs: briefs}
	t.Cleanup(func() { account.Facade = orig })
}

// userBriefsStub 测试替身：只覆写 UserBriefs（其余方法不被本包用例触达）。
type userBriefsStub struct {
	account.IFacade
	briefs []account.UserBrief
}

func (s userBriefsStub) UserBriefs(_ context.Context, ids ...int64) ([]account.UserBrief, error) {
	out := make([]account.UserBrief, 0, len(ids))
	for _, id := range ids {
		for _, b := range s.briefs {
			if uint(b.ID) == uint(id) {
				out = append(out, b)
			}
		}
	}
	return out, nil
}

// TestHTTPSuperRoleDeleteRejected 删除保留角色 super 拒绝。
func TestHTTPSuperRoleDeleteRejected(t *testing.T) {
	r := superRouter(t)

	code, body := Do(r, http.MethodDelete, fmt.Sprintf("/admin/rbac/roles/%d", superID(t)), nil)
	assertBizError(t, code, body, http.StatusForbidden, ecode.RoleSuperProtected.Code())
}

// TestHTTPSuperRoleDisableRejected 停用保留角色 super（state→0）拒绝。
func TestHTTPSuperRoleDisableRejected(t *testing.T) {
	r := superRouter(t)

	code, body := Do(r, http.MethodPut, fmt.Sprintf("/admin/rbac/roles/%d", superID(t)), map[string]any{
		"title": "super", "state": 0, "dataScope": 1,
	})
	assertBizError(t, code, body, http.StatusForbidden, ecode.RoleSuperProtected.Code())
}

// TestHTTPSuperRoleRetitleRejected 修改保留角色 super 的标题拒绝。
func TestHTTPSuperRoleRetitleRejected(t *testing.T) {
	r := superRouter(t)

	code, body := Do(r, http.MethodPut, fmt.Sprintf("/admin/rbac/roles/%d", superID(t)), map[string]any{
		"title": "super-renamed", "state": 1, "dataScope": 1,
	})
	assertBizError(t, code, body, http.StatusForbidden, ecode.RoleSuperProtected.Code())
}

// TestHTTPSuperRoleCreateRejected 新建标题为 super 的角色拒绝。
func TestHTTPSuperRoleCreateRejected(t *testing.T) {
	r := superRouter(t)

	code, body := Do(r, http.MethodPost, "/admin/rbac/roles", map[string]any{
		"title": "super", "state": 1, "dataScope": 1,
	})
	assertBizError(t, code, body, http.StatusForbidden, ecode.RoleSuperProtected.Code())
}

// TestHTTPSuperRoleRemarkAllowed 修改 super 的备注照常放行（标题与状态不动）。
func TestHTTPSuperRoleRemarkAllowed(t *testing.T) {
	r := superRouter(t)

	code, body := Do(r, http.MethodPut, fmt.Sprintf("/admin/rbac/roles/%d", superID(t)), map[string]any{
		"title": "super", "state": 1, "dataScope": 1, "remark": "httptest-备注",
	})
	require.True(t, code == http.StatusOK || code == http.StatusCreated, "改备注应放行，body: %s", body)
}

// TestHTTPLastSuperHolderReplaceRejected 换绑后系统失去最后一个有效 super
// 持有人拒绝（启用角色+有效绑定口径的持有者计数）。
func TestHTTPLastSuperHolderReplaceRejected(t *testing.T) {
	r := superRouter(t)
	ensureAccountUsers(t, 811)
	viewer := createRole(t, "httptest-super-guard-viewer")
	t.Cleanup(func() {
		db, _ := global.Database().Get(dao.DBName())
		db.Exec("DELETE FROM rbac_user_roles WHERE role_id = ?", viewer)
		db.Exec("DELETE FROM roles WHERE id = ?", viewer)
	})

	code, body := Do(r, http.MethodPut, "/admin/rbac/roles/users/811", map[string]any{
		"roleIds": []uint{viewer},
	})
	assertBizError(t, code, body, http.StatusForbidden, ecode.SuperHolderProtected.Code())
}

// TestHTTPNonLastSuperHolderReplaceAllowed 非最后一个持有人换绑放行：
// 另有 813 同持 super，811 换成普通角色不触最后持有人守卫。改动 super
// 持有人的角色集须由 super 持有人操作——此处操作者为另一位持有人 813。
func TestHTTPNonLastSuperHolderReplaceAllowed(t *testing.T) {
	seedGuard(t)
	r := NewRouter(813)
	ctx := context.Background()
	ensureAccountUsers(t, 811)
	viewer := createRole(t, "httptest-super-guard-viewer2")
	t.Cleanup(func() {
		db, _ := global.Database().Get(dao.DBName())
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id IN (811, 813) OR role_id = ?", viewer)
		db.Exec("DELETE FROM roles WHERE id = ?", viewer)
		_ = core.InvalidatePermSet(context.Background())
	})
	super, err := dao.NewRole().FirstByTitle(ctx, core.RoleSuper)
	require.NoError(t, err)
	require.NoError(t, dao.NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{{UserID: 813, RoleID: super.ID}}))

	code, body := Do(r, http.MethodPut, "/admin/rbac/roles/users/811", map[string]any{
		"roleIds": []uint{viewer},
	})
	require.Equal(t, http.StatusOK, code, "非最后持有人换绑应放行，body: %s", body)
}

// TestHTTPNonLastSuperHolderSelfRevokeDenied 非最后一个持有人也不能移除
// 自己的 super 角色（自摘拒绝，与最后持有人守卫是两条规则）。
func TestHTTPNonLastSuperHolderSelfRevokeDenied(t *testing.T) {
	r := superRouter(t)
	ctx := context.Background()
	ensureAccountUsers(t, 811, 813)
	viewer := createRole(t, "httptest-super-guard-viewer3")
	t.Cleanup(func() {
		db, _ := global.Database().Get(dao.DBName())
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id IN (811, 813) OR role_id = ?", viewer)
		db.Exec("DELETE FROM roles WHERE id = ?", viewer)
		_ = core.InvalidatePermSet(context.Background())
	})
	super, err := dao.NewRole().FirstByTitle(ctx, core.RoleSuper)
	require.NoError(t, err)
	require.NoError(t, dao.NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{{UserID: 813, RoleID: super.ID}}))

	code, body := Do(r, http.MethodPut, "/admin/rbac/roles/users/811", map[string]any{
		"roleIds": []uint{viewer},
	})
	assertBizError(t, code, body, http.StatusBadRequest, ecode.RoleSelfSuperRevokeDenied.Code())

	ids, err := dao.NewRbacUserRole().RoleIDsOfUser(ctx, 811)
	require.NoError(t, err)
	assert.Equal(t, []uint{super.ID}, ids, "拒绝时零变更：811 仍持 super")
}
