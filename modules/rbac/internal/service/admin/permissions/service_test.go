package permissions

import (
	"context"
	"testing"
	"time"

	"github.com/gomooth/xerror"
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

// TestToEntity 转换函数行为固化（显式转换全字段清单）。
func TestToEntity(t *testing.T) {
	ts := time.Date(2026, 12, 1, 10, 30, 0, 0, time.Local)
	menuID := uint(7)
	p := &model.Permission{
		ID: 9, Type: attr.PermissionType(1), Title: "用户列表",
		Method: "GET", Path: "/admin/account/users", State: 1,
		MenuID:    &menuID,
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
	require.NotNil(t, e.MenuID)
	assert.Equal(t, menuID, *e.MenuID)
}

// TestPaginateFilterTypeInvalid 列表 type 过滤值域校验：非法值拒绝并返回业务码（原形态裸错误，无业务码）。
func TestPaginateFilterTypeInvalid(t *testing.T) {
	typeVal := uint8(99)
	_, _, err := new(Service).Paginate(context.Background(), &PaginateRequest{FilterType: &typeVal})
	assert.Error(t, err, "非法权限点类型应拒绝")
	assert.True(t, xerror.IsErrorCode(err, ecode.PermissionTypeInvalid.Code()), "应返回权限点类型非法业务码，got %v", err)
}

// setupPermModify 归属菜单编辑用例的表结构与种子清理（internal 包不跑模块
// 迁移——表按 model 自建；清理仅限本用例前缀，防跨用例互踩）。
func setupPermModify(t *testing.T) {
	t.Helper()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Permission{}, &model.Menu{}))
	cleanup := func() {
		db.Exec("DELETE FROM permissions WHERE path LIKE '/perm-modify/%'")
		db.Exec("DELETE FROM menus WHERE path LIKE '/perm-modify%'")
	}
	cleanup()
	t.Cleanup(cleanup)
}

// TestPermissionModifyMenuID 归属菜单三态（省略不改 / 0 钉未归属 / >0 归属须
// 菜单存在）与页面入口锁定（携带 menuId 一律拒绝，判定先于菜单存在性）。
func TestPermissionModifyMenuID(t *testing.T) {
	setupPermModify(t)
	ctx := context.Background()
	svc := new(Service)

	db, _ := global.Database().Get(dao.DBName())
	menu := &model.Menu{ParentID: 0, Title: "pmenu-m", Type: attr.MenuTypePage, Path: "/perm-modify-m", Sort: 1, State: 1}
	require.NoError(t, db.Create(menu).Error)

	plain := &model.Permission{Type: attr.PermissionTypeAPI, Title: "pmenu-plain", Method: "GET", Path: "/perm-modify/plain", State: 1}
	require.NoError(t, db.Create(plain).Error)
	entry := &model.Permission{Type: attr.PermissionTypeAPI, Title: "pmenu-entry", Method: "GET", Path: "/perm-modify/entry", State: 1}
	require.NoError(t, db.Create(entry).Error)
	require.NoError(t, db.Create(&model.Menu{ParentID: 0, Title: "pmenu-entry", Type: attr.MenuTypePage,
		Path: "/perm-modify-entry", PermissionID: entry.ID, Sort: 1, State: 1}).Error)

	// 页面入口点携带 menuId → 101032
	_, err := svc.Modify(ctx, entry.ID, &ModifyPermissionRequest{MenuID: &menu.ID})
	assert.True(t, xerror.IsErrorCode(err, ecode.PermissionMenuLocked.Code()), "入口点携带 menuId 应拒绝，got %v", err)

	// 入口锁定判定先于菜单存在性：menuId 指向不存在的菜单仍返 101032
	missing := uint(999)
	_, err = svc.Modify(ctx, entry.ID, &ModifyPermissionRequest{MenuID: &missing})
	assert.True(t, xerror.IsErrorCode(err, ecode.PermissionMenuLocked.Code()), "入口锁定判定应先于菜单存在性，got %v", err)

	// menuId 指向不存在的菜单 → 101008
	_, err = svc.Modify(ctx, plain.ID, &ModifyPermissionRequest{MenuID: &missing})
	assert.True(t, xerror.IsErrorCode(err, ecode.MenusNotFound.Code()), "菜单不存在应返回菜单不存在业务码，got %v", err)

	// 归属：menuId=菜单 id → 落库且实体回传
	modified, err := svc.Modify(ctx, plain.ID, &ModifyPermissionRequest{MenuID: &menu.ID})
	require.NoError(t, err)
	require.NotNil(t, modified.MenuID)
	assert.Equal(t, menu.ID, *modified.MenuID)
	var row model.Permission
	require.NoError(t, db.Where("id = ?", plain.ID).First(&row).Error)
	require.NotNil(t, row.MenuID)
	assert.Equal(t, menu.ID, *row.MenuID)

	// menuId=0 → 钉为未归属（落 0 而非 NULL）
	pinZero := uint(0)
	modified, err = svc.Modify(ctx, plain.ID, &ModifyPermissionRequest{MenuID: &pinZero})
	require.NoError(t, err)
	require.NotNil(t, modified.MenuID)
	assert.Equal(t, uint(0), *modified.MenuID)
	row = model.Permission{}
	require.NoError(t, db.Where("id = ?", plain.ID).First(&row).Error)
	require.NotNil(t, row.MenuID, "钉未归属应落 0 而非 NULL")
	assert.Equal(t, uint(0), *row.MenuID)

	// 省略 menuId → 不改现值
	modified, err = svc.Modify(ctx, plain.ID, &ModifyPermissionRequest{})
	require.NoError(t, err)
	require.NotNil(t, modified.MenuID)
	assert.Equal(t, uint(0), *modified.MenuID, "省略 menuId 不应改动现值")
}
