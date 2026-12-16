package roles

import (
	"context"
	"testing"
	"time"

	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

func setupRoles(t *testing.T) {
	t.Helper()
	db, _ := global.Database().Get(dao.DBName())
	// 角色授权合并写入同时落菜单绑定：menus/role_menus 两表一并自建
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{},
		&model.Menu{}, &model.RoleMenu{}))
	cleanup := func() {
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id IN (601, 602, 603, 604)")
		db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE title LIKE 'svc-roles-%')")
		db.Exec("DELETE FROM roles WHERE title LIKE 'svc-roles-%'")
	}
	cleanup()
	t.Cleanup(cleanup)
}

// TestRolesCRUD 域行为全链路：创建→详情→修改→列表→删除；标题冲突；
// 写路径触发权限集失效（版本号 bump 不报错）。
func TestRolesCRUD(t *testing.T) {
	setupRoles(t)
	ctx := context.Background()
	svc := new(Service)

	// 创建
	in := &CreateRequest{Title: "svc-roles-admin", Remark: "运营", State: 1, DataScope: 1}
	require.NoError(t, in.Validate())
	created, err := svc.Create(ctx, in)
	require.NoError(t, err)
	require.NotNil(t, created)
	assert.NotZero(t, created.ID)
	assert.Equal(t, "svc-roles-admin", created.Title)

	// 标题冲突（唯一约束语义 → 业务错误码）
	_, err = svc.Create(ctx, &CreateRequest{Title: "svc-roles-admin", State: 1, DataScope: 1})
	assert.Error(t, err, "重复标题应返回冲突错误")

	// 详情
	got, err := svc.First(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, "svc-roles-admin", got.Title)

	// 修改（改备注+状态）
	modified, err := svc.Modify(ctx, created.ID, &ModifyRequest{CreateRequest{Title: "svc-roles-admin2", Remark: "改备注", State: 1, DataScope: 2}})
	require.NoError(t, err)
	assert.Equal(t, "svc-roles-admin2", modified.Title)
	assert.Equal(t, "改备注", modified.Remark)

	// 列表（过滤标题）
	list, total, err := svc.Paginate(ctx, &PaginateRequest{FilterTitleLike: "svc-roles-admin2"})
	require.NoError(t, err)
	assert.Equal(t, uint(1), total)
	assert.Len(t, list, 1)

	// 删除（软删）
	require.NoError(t, svc.Delete(ctx, created.ID))
	_, err = svc.First(ctx, created.ID)
	assert.Error(t, err, "软删后详情应 404 语义")
}

// TestRoleAuthorizationReplace 角色授权全量替换（PUT）语义：差集增删、保留
// 交集；写后失效；不存在的权限点拒绝且零变更；非 super 操作者新增未持有权限点
// 预检即拒；保留角色 super 的授权不可替换。操作者为 super 持有人（可授任意权限点）。
func TestRoleAuthorizationReplace(t *testing.T) {
	setupRoles(t)
	ctx := context.Background()
	super := bindSuper(t, 603)
	actor := uint(603)

	role, err := new(Service).Create(ctx, &CreateRequest{Title: "svc-roles-perm", State: 1, DataScope: 1})
	require.NoError(t, err)

	db, _ := global.Database().Get(dao.DBName())
	p1 := &model.Permission{Type: attr.PermissionTypeAPI, Title: "r1", Method: "GET", Path: "/admin/rbac/svc-r1", State: 1}
	p2 := &model.Permission{Type: attr.PermissionTypeAPI, Title: "r2", Method: "GET", Path: "/admin/rbac/svc-r2", State: 1}
	p3 := &model.Permission{Type: attr.PermissionTypeAPI, Title: "r3", Method: "GET", Path: "/admin/rbac/svc-r3", State: 1}
	require.NoError(t, db.Create(p1).Error)
	require.NoError(t, db.Create(p2).Error)
	require.NoError(t, db.Create(p3).Error)
	t.Cleanup(func() {
		db.Exec("DELETE FROM permissions WHERE path IN (?, ?, ?)", p1.Path, p2.Path, p3.Path)
	})

	svc := new(Service)
	// 初次全量：[p1, p2]（乱序提交，回读升序）
	require.NoError(t, svc.ReplaceAuthorization(ctx, actor, role.ID,
		&AuthorizationSnapshot{PermissionIDs: []uint{p2.ID, p1.ID}}))
	got, err := svc.Authorization(ctx, role.ID)
	require.NoError(t, err)
	assert.Equal(t, []uint{p1.ID, p2.ID}, got.PermissionIDs)
	assert.Empty(t, got.MenuIDs)

	// 再替换：[p2, p3]——p1 删、p2 留、p3 增
	require.NoError(t, svc.ReplaceAuthorization(ctx, actor, role.ID,
		&AuthorizationSnapshot{PermissionIDs: []uint{p3.ID, p2.ID}}))
	got, err = svc.Authorization(ctx, role.ID)
	require.NoError(t, err)
	assert.Equal(t, []uint{p2.ID, p3.ID}, got.PermissionIDs, "全量替换语义：差集增删保留交集")

	// 不存在的权限点 → 拒绝且零变更
	err = svc.ReplaceAuthorization(ctx, actor, role.ID, &AuthorizationSnapshot{PermissionIDs: []uint{p3.ID, 99999}})
	assert.Error(t, err, "绑定不存在的权限点应拒绝")
	got, err = svc.Authorization(ctx, role.ID)
	require.NoError(t, err)
	assert.Equal(t, []uint{p2.ID, p3.ID}, got.PermissionIDs, "拒绝时零变更（事务回滚语义）")

	// 非 super 操作者（604 无绑定）新增未持有权限点：预检即拒
	assertServiceCode(t, svc.ReplaceAuthorization(ctx, 604, role.ID,
		&AuthorizationSnapshot{PermissionIDs: []uint{p1.ID}}), ecode.AuthorizationExceedsActor.Code())
	// 保留角色 super 的授权不可替换
	assertServiceCode(t, svc.ReplaceAuthorization(ctx, actor, super.ID,
		&AuthorizationSnapshot{PermissionIDs: []uint{p1.ID}}), ecode.RoleSuperProtected.Code())
	// 角色不存在：写入与回读均报错
	assert.Error(t, svc.ReplaceAuthorization(ctx, actor, 99999, &AuthorizationSnapshot{}), "角色不存在应拒绝")
	_, err = svc.Authorization(ctx, 99999)
	assert.Error(t, err, "角色不存在回读应报错")

	got, err = svc.Authorization(ctx, role.ID)
	require.NoError(t, err)
	assert.Equal(t, []uint{p2.ID, p3.ID}, got.PermissionIDs, "拒绝时零变更")
}

// TestAuthorizationSnapshotValidate 请求校验：任一 id 为 0 拒绝（参数错误）；
// 空集=清空绑定，放行。
func TestAuthorizationSnapshotValidate(t *testing.T) {
	assert.NoError(t, (&AuthorizationSnapshot{MenuIDs: []uint{1}, PermissionIDs: []uint{2}}).Validate())
	assert.NoError(t, (&AuthorizationSnapshot{}).Validate(), "空集=清空绑定，放行")

	err := (&AuthorizationSnapshot{MenuIDs: []uint{1, 0}}).Validate()
	assert.Error(t, err)
	assert.True(t, xerror.IsErrorCode(err, xcode.RequestParamError.Code()), "菜单 id 为 0 应返回参数错误，got %v", err)

	err = (&AuthorizationSnapshot{PermissionIDs: []uint{0}}).Validate()
	assert.Error(t, err)
	assert.True(t, xerror.IsErrorCode(err, xcode.RequestParamError.Code()), "权限点 id 为 0 应返回参数错误，got %v", err)
}

// TestUserRoleReplace 用户角色全量替换（PUT）语义：差集增删+失效扇出。
// 操作者为 super 持有人（可授予任意角色）。
func TestUserRoleReplace(t *testing.T) {
	setupRoles(t)
	ctx := context.Background()
	bindSuper(t, 603)
	actor := uint(603)

	role, err := new(Service).Create(ctx, &CreateRequest{Title: "svc-roles-bind", State: 1, DataScope: 1})
	require.NoError(t, err)

	svc := new(Service)
	require.NoError(t, svc.ReplaceUserRoles(ctx, actor, 601, []uint{role.ID}))
	require.NoError(t, svc.ReplaceUserRoles(ctx, actor, 602, []uint{role.ID}))

	roles, err := dao.NewRole().RolesOfUser(ctx, 601)
	require.NoError(t, err)
	assert.Len(t, roles, 1)

	// 601 换绑为空（清空）
	require.NoError(t, svc.ReplaceUserRoles(ctx, actor, 601, nil))
	roles, err = dao.NewRole().RolesOfUser(ctx, 601)
	require.NoError(t, err)
	assert.Empty(t, roles)

	// 602 保持
	roles, err = dao.NewRole().RolesOfUser(ctx, 602)
	require.NoError(t, err)
	assert.Len(t, roles, 1)

	// 不存在的角色拒绝
	err = svc.ReplaceUserRoles(ctx, actor, 601, []uint{99999})
	assert.Error(t, err)
}

// TestProfile 当前用户角色与权限集出口。
func TestProfile(t *testing.T) {
	setupRoles(t)
	ctx := context.Background()

	role, err := new(Service).Create(ctx, &CreateRequest{Title: "svc-roles-profile", State: 1, DataScope: 1})
	require.NoError(t, err)

	db, _ := global.Database().Get(dao.DBName())
	perm := &model.Permission{Type: 1, Title: "profile-p", Method: "GET", Path: "/admin/rbac/svc-profile", State: 1}
	require.NoError(t, db.Create(perm).Error)
	require.NoError(t, db.Create(&model.RolePermission{RoleID: role.ID, PermissionID: perm.ID}).Error)
	require.NoError(t, db.Create(&model.RbacUserRole{UserID: 602, RoleID: role.ID}).Error)

	p, err := new(Service).Profile(ctx, 602)
	require.NoError(t, err)
	assert.Len(t, p.Roles, 1)
	assert.Equal(t, "svc-roles-profile", p.Roles[0].Title)
	assert.NotEmpty(t, p.Permissions, "profile 应含权限点集")

	// 无绑定用户：空集非错误
	p, err = new(Service).Profile(ctx, 601)
	require.NoError(t, err)
	assert.Empty(t, p.Roles)
}

// TestEntityConversion 转换函数行为固化（显式转换全字段清单，
// 兜底转正不漏字段）。
func TestEntityConversion(t *testing.T) {
	ts := time.Date(2026, 12, 1, 10, 30, 0, 0, time.Local)
	r := &model.Role{
		ID: 7, Title: "运营", Remark: "备注x", State: 1,
		DataScope: attr.DataScope(2), CreatedAt: ts, UpdatedAt: ts,
	}

	e := toEntity(r)
	assert.Equal(t, uint(7), e.ID)
	assert.Equal(t, "2026-12-01 10:30:00", e.CreatedTime)
	assert.Equal(t, "2026-12-01 10:30:00", e.UpdatedTime)
	assert.Equal(t, "运营", e.Title)
	assert.Equal(t, "备注x", e.Remark)
	assert.Equal(t, int8(1), e.State)
	assert.Equal(t, uint8(2), e.DataScope)

	rb := toRoleBrief(r)
	assert.Equal(t, uint(7), rb.ID)
	assert.Equal(t, "2026-12-01 10:30:00", rb.CreatedTime)
	assert.Equal(t, "2026-12-01 10:30:00", rb.UpdatedTime)
	assert.Equal(t, "运营", rb.Title)
	assert.Equal(t, int8(1), rb.State)

	p := &model.Permission{
		ID: 9, Type: attr.PermissionType(1), Title: "用户列表",
		Method: "GET", Path: "/users", CreatedAt: ts, UpdatedAt: ts,
	}
	pb := toPermBrief(p)
	assert.Equal(t, uint(9), pb.ID)
	assert.Equal(t, "2026-12-01 10:30:00", pb.CreatedTime)
	assert.Equal(t, "2026-12-01 10:30:00", pb.UpdatedTime)
	assert.Equal(t, uint8(1), pb.Type)
	assert.Equal(t, "用户列表", pb.Title)
	assert.Equal(t, "GET", pb.Method)
	assert.Equal(t, "/users", pb.Path)
}
