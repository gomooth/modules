package roles

import (
	"context"
	"errors"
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
	// 角色授权合并写入同时落菜单绑定：menus/role_menus 两表一并自建；
	// 直授表供权限点持有集（角色路径 ∪ 直授）读取
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{},
		&model.Menu{}, &model.RoleMenu{}, &model.RbacUserPermission{}))
	cleanup := func() {
		db.Exec("DELETE FROM rbac_user_permissions WHERE user_id IN (601, 602, 603, 604)")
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
// 在预检即拒（预检与事务内判定同一函数、同一业务码）；保留角色 super 的授权
// 不可替换。操作者为 super 持有人（可授任意权限点）。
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

	// 非 super 操作者（604 无绑定）新增未持有权限点：预检即拒（业务码与事务内一致）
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

// TestUserPermissionReplace 用户直授权限全量替换（PUT）语义：差集增删+回读升序；
// 不存在的权限点拒绝且零变更；非 super 操作者新增未持有权限点、对 super 持有人
// 直授均在预检即拒（预检与事务内判定同一函数、同一业务码）、授自己持有的放行。
// 操作者为 super 持有人。
func TestUserPermissionReplace(t *testing.T) {
	setupRoles(t)
	ctx := context.Background()
	bindSuper(t, 603)
	actor := uint(603)

	// 非 super 操作者 604 经角色只持有 p1
	role, err := new(Service).Create(ctx, &CreateRequest{Title: "svc-roles-direct", State: 1, DataScope: 1})
	require.NoError(t, err)
	db, _ := global.Database().Get(dao.DBName())
	p1 := &model.Permission{Type: attr.PermissionTypeAPI, Title: "d1", Method: "GET", Path: "/admin/rbac/svc-d1", State: 1}
	p2 := &model.Permission{Type: attr.PermissionTypeAPI, Title: "d2", Method: "GET", Path: "/admin/rbac/svc-d2", State: 1}
	p3 := &model.Permission{Type: attr.PermissionTypeAPI, Title: "d3", Method: "GET", Path: "/admin/rbac/svc-d3", State: 1}
	p4 := &model.Permission{Type: attr.PermissionTypeAPI, Title: "d4", Method: "GET", Path: "/admin/rbac/svc-d4", State: 1}
	for _, p := range []*model.Permission{p1, p2, p3, p4} {
		require.NoError(t, db.Create(p).Error)
	}
	t.Cleanup(func() {
		db.Exec("DELETE FROM permissions WHERE path IN (?, ?, ?, ?)", p1.Path, p2.Path, p3.Path, p4.Path)
	})
	require.NoError(t, db.Create(&model.RolePermission{RoleID: role.ID, PermissionID: p1.ID}).Error)
	require.NoError(t, db.Create(&model.RbacUserRole{UserID: 604, RoleID: role.ID}).Error)

	svc := new(Service)
	// 初次全量：[p1, p2]（乱序提交，回读升序）
	require.NoError(t, svc.ReplaceUserPermissions(ctx, actor, 601, []uint{p2.ID, p1.ID}))
	assert.Equal(t, []uint{p1.ID, p2.ID}, permBriefIDs(userPermissionList(t, svc, ctx, 601)))

	// 再替换：[p2, p3]——p1 删、p2 留、p3 增
	require.NoError(t, svc.ReplaceUserPermissions(ctx, actor, 601, []uint{p3.ID, p2.ID}))
	assert.Equal(t, []uint{p2.ID, p3.ID}, permBriefIDs(userPermissionList(t, svc, ctx, 601)), "全量替换语义：差集增删保留交集")

	// 不存在的权限点 → 拒绝且零变更
	assertServiceCode(t, svc.ReplaceUserPermissions(ctx, actor, 601, []uint{p3.ID, 99999}), ecode.PermissionsNotFound.Code())
	assert.Equal(t, []uint{p2.ID, p3.ID}, permBriefIDs(userPermissionList(t, svc, ctx, 601)), "拒绝时零变更")

	// 非 super 操作者 604 新增未持有的 p4（连同自己持有的 p1 一起提交）：预检即拒
	// （业务码与事务内一致）
	assertServiceCode(t, svc.ReplaceUserPermissions(ctx, 604, 601, []uint{p1.ID, p4.ID}), ecode.AuthorizationExceedsActor.Code())
	assert.Equal(t, []uint{p2.ID, p3.ID}, permBriefIDs(userPermissionList(t, svc, ctx, 601)), "拒绝时零变更")

	// 非 super 操作者 604 对 super 持有人 603 直授：预检即拒（同一判定函数）
	assertServiceCode(t, svc.ReplaceUserPermissions(ctx, 604, 603, []uint{p1.ID}), ecode.RoleSuperPrivilegeRequired.Code())

	// 非 super 操作者 604 直授自己持有的 p1 放行；收回未持有的 p2/p3 放行
	require.NoError(t, svc.ReplaceUserPermissions(ctx, 604, 601, []uint{p1.ID}))
	assert.Equal(t, []uint{p1.ID}, permBriefIDs(userPermissionList(t, svc, ctx, 601)))
	require.NoError(t, svc.ReplaceUserPermissions(ctx, 604, 601, nil))
	assert.Empty(t, permBriefIDs(userPermissionList(t, svc, ctx, 601)))

	// 无直授用户：空集非 nil、非错误
	assert.Empty(t, permBriefIDs(userPermissionList(t, svc, ctx, 602)))
}

// userPermissionList service 直授列表回读。
func userPermissionList(t *testing.T, svc *Service, ctx context.Context, userID uint) []PermBrief {
	t.Helper()
	list, err := svc.UserPermissions(ctx, userID)
	require.NoError(t, err)
	require.NotNil(t, list, "空集为非 nil 空切片")
	return list
}

// permBriefIDs 权限点简要列表的 id 序列（保持顺序）。
func permBriefIDs(list []PermBrief) []uint {
	ids := make([]uint, 0, len(list))
	for _, p := range list {
		ids = append(ids, p.ID)
	}
	return ids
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

// TestIsUniqueViolationDialects 唯一冲突跨方言识别：MySQL/sqlite/PostgreSQL
// 三种驱动文案命中；其余错误（含仅列名含 unique 的普通错误、正文恰好含 23505
// 数字的非唯一冲突错误、其他 SQLSTATE 的约束错误）不误判。
func TestIsUniqueViolationDialects(t *testing.T) {
	hits := []string{
		// MySQL：Duplicate entry
		"Error 1062 (23000): Duplicate entry 'svc-dup' for key 'roles.title'",
		// sqlite：UNIQUE constraint failed
		"UNIQUE constraint failed: roles.title",
		// PostgreSQL：duplicate key + SQLSTATE 23505（驱动原样文案）
		`ERROR: duplicate key value violates unique constraint "roles_title_key" (SQLSTATE 23505)`,
		`ERROR: duplicate key value violates unique constraint "x" (SQLSTATE 23505)`,
	}
	for _, msg := range hits {
		assert.True(t, dao.IsUniqueViolation(errors.New(msg)), "应识别为唯一冲突: %s", msg)
	}

	misses := []string{
		"Error 1146 (42S02): Table 'platform.roles' doesn't exist",
		"Unknown column 'unique_title' in 'field list'",
		"database is locked",
		// 正文含 23505 数字但非 SQLSTATE 标注
		"Error 1213 (40001): Deadlock found when trying to get lock; try restarting transaction id=1235050",
		"pq: could not serialize access due to concurrent update, trace=23505",
		// 其他 SQLSTATE 的约束错误不是唯一冲突（23503 外键违反）
		`ERROR: insert or update on table "role_permissions" violates foreign key constraint "fk" (SQLSTATE 23503)`,
	}
	for _, msg := range misses {
		assert.False(t, dao.IsUniqueViolation(errors.New(msg)), "不应误判为唯一冲突: %q", msg)
	}
	assert.False(t, dao.IsUniqueViolation(nil))

	// 服务层唯一冲突兜底走同一判定
	assert.True(t, isDuplicateEntry(errors.New("UNIQUE constraint failed: roles.title")))
	assert.False(t, isDuplicateEntry(errors.New("boom")))
	assert.False(t, isDuplicateEntry(nil))
}

// TestRolesOfUsersFiltersInactive 批量用户角色：停用角色不计入、无角色用户
// 空角色条目（空数组非 null）、条目按 userId 升序。
func TestRolesOfUsersFiltersInactive(t *testing.T) {
	setupRoles(t)
	ctx := context.Background()

	active, err := new(Service).Create(ctx, &CreateRequest{Title: "svc-roles-batch-active", State: 1, DataScope: 1})
	require.NoError(t, err)
	inactive, err := new(Service).Create(ctx, &CreateRequest{Title: "svc-roles-batch-off", State: 1, DataScope: 1})
	require.NoError(t, err)

	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.Create(&model.RbacUserRole{UserID: 603, RoleID: active.ID}).Error)
	require.NoError(t, db.Create(&model.RbacUserRole{UserID: 603, RoleID: inactive.ID}).Error)
	require.NoError(t, db.Create(&model.RbacUserRole{UserID: 602, RoleID: active.ID}).Error)
	require.NoError(t, db.Model(&model.Role{}).Where("id = ?", inactive.ID).Update("state", 0).Error)

	// 入参乱序（604 无任何绑定）：条目仍按 userId 升序
	items, err := new(Service).RolesOfUsers(ctx, []uint{604, 602, 603})
	require.NoError(t, err)
	require.Len(t, items, 3, "每个查询用户各一条目")
	assert.Equal(t, []uint{602, 603, 604}, []uint{items[0].UserID, items[1].UserID, items[2].UserID})

	// 用户 602：仅启用角色计入
	if assert.Len(t, items[0].Roles, 1) {
		assert.Equal(t, active.ID, items[0].Roles[0].ID)
	}
	// 用户 603：停用角色不计入
	if assert.Len(t, items[1].Roles, 1, "用户 603 的停用角色不应计入") {
		assert.Equal(t, active.ID, items[1].Roles[0].ID)
	}
	// 用户 604：无角色用户为空数组条目（非 null）
	if assert.NotNil(t, items[2].Roles, "无角色用户应为空数组而非 null") {
		assert.Empty(t, items[2].Roles)
	}
}
