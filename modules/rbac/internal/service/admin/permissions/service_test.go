package permissions

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eko/gocache/lib/v4/store"
	"github.com/gomooth/locker"
	"github.com/gomooth/xerror"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/core"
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
	_, err := svc.Modify(ctx, entry.ID, &ModifyPermissionRequest{Title: "pmenu-entry", State: 1, MenuID: &menu.ID})
	assert.True(t, xerror.IsErrorCode(err, ecode.PermissionMenuLocked.Code()), "入口点携带 menuId 应拒绝，got %v", err)

	// 入口锁定判定先于菜单存在性：menuId 指向不存在的菜单仍返 101032
	missing := uint(999)
	_, err = svc.Modify(ctx, entry.ID, &ModifyPermissionRequest{Title: "pmenu-entry", State: 1, MenuID: &missing})
	assert.True(t, xerror.IsErrorCode(err, ecode.PermissionMenuLocked.Code()), "入口锁定判定应先于菜单存在性，got %v", err)

	// menuId 指向不存在的菜单 → 101008
	_, err = svc.Modify(ctx, plain.ID, &ModifyPermissionRequest{Title: "pmenu-plain", State: 1, MenuID: &missing})
	assert.True(t, xerror.IsErrorCode(err, ecode.MenusNotFound.Code()), "菜单不存在应返回菜单不存在业务码，got %v", err)

	// 归属：menuId=菜单 id → 落库且实体回传
	modified, err := svc.Modify(ctx, plain.ID, &ModifyPermissionRequest{Title: "pmenu-plain", State: 1, MenuID: &menu.ID})
	require.NoError(t, err)
	require.NotNil(t, modified.MenuID)
	assert.Equal(t, menu.ID, *modified.MenuID)
	var row model.Permission
	require.NoError(t, db.Where("id = ?", plain.ID).First(&row).Error)
	require.NotNil(t, row.MenuID)
	assert.Equal(t, menu.ID, *row.MenuID)

	// menuId=0 → 钉为未归属（落 0 而非 NULL）
	pinZero := uint(0)
	modified, err = svc.Modify(ctx, plain.ID, &ModifyPermissionRequest{Title: "pmenu-plain", State: 1, MenuID: &pinZero})
	require.NoError(t, err)
	require.NotNil(t, modified.MenuID)
	assert.Equal(t, uint(0), *modified.MenuID)
	row = model.Permission{}
	require.NoError(t, db.Where("id = ?", plain.ID).First(&row).Error)
	require.NotNil(t, row.MenuID, "钉未归属应落 0 而非 NULL")
	assert.Equal(t, uint(0), *row.MenuID)

	// 省略 menuId → 不改现值
	modified, err = svc.Modify(ctx, plain.ID, &ModifyPermissionRequest{Title: "pmenu-plain", State: 1})
	require.NoError(t, err)
	require.NotNil(t, modified.MenuID)
	assert.Equal(t, uint(0), *modified.MenuID, "省略 menuId 不应改动现值")
}

// permVerOf 读权限集缓存版本号（键形态为 core 权限集缓存的文档化契约）。三态
// 分明：cache 未启用（StringCacheManager 报错）→ 显式跳过用例（失效为 no-op，
// 版本号观测无从成立，跳过须可见）；缺键（store.NotFound）→ ok=false，由调用方按
// 「键应存在」断言；其余读错误（连接抖动等）与非法版本号直接致命——瞬时读错
// 不得把失效断言静默略过。
func permVerOf(t *testing.T, ctx context.Context) (int, bool) {
	t.Helper()
	cacher, err := global.StringCacheManager()
	if err != nil {
		t.Skipf("缓存未启用（[data.cache] enabled=false）——InvalidatePermSet 为 no-op，跳过版本号观测")
	}
	v, err := cacher.Get(ctx, "rbac:perm:ver")
	if err != nil {
		if errors.Is(err, store.NotFound{}) {
			return 0, false
		}
		require.NoError(t, err, "缓存版本号读失败（非缺键）不得静默略过失效断言")
	}
	n, err := strconv.Atoi(v)
	require.NoError(t, err, "缓存版本号应为十进制整数，got %q", v)
	return n, true
}

// TestPermissionModifyTitleState 名称与启停编辑（全量替换）：合法修改落库并
// 失效权限集缓存（版本号 bump）；title 空/65 字 → 101030；state=2 → 101031；
// 校验拒绝零写。
func TestPermissionModifyTitleState(t *testing.T) {
	setupPermModify(t)
	ctx := context.Background()
	svc := new(Service)
	db, _ := global.Database().Get(dao.DBName())

	p := &model.Permission{Type: attr.PermissionTypeAPI, Title: "ts-origin", Method: "GET", Path: "/perm-modify/ts", State: 1}
	require.NoError(t, db.Create(p).Error)

	// 校验拒绝：title 空 / 65 字（rune 口径）/ state=2
	_, err := svc.Modify(ctx, p.ID, &ModifyPermissionRequest{Title: "", State: 1})
	assert.True(t, xerror.IsErrorCode(err, ecode.PermissionTitleInvalid.Code()), "空 title 应拒绝，got %v", err)
	_, err = svc.Modify(ctx, p.ID, &ModifyPermissionRequest{Title: strings.Repeat("汉", 65), State: 1})
	assert.True(t, xerror.IsErrorCode(err, ecode.PermissionTitleInvalid.Code()), "65 字 title 应拒绝，got %v", err)
	_, err = svc.Modify(ctx, p.ID, &ModifyPermissionRequest{Title: "ts-renamed", State: 2})
	assert.True(t, xerror.IsErrorCode(err, ecode.PermissionStateInvalid.Code()), "state=2 应拒绝，got %v", err)

	var row model.Permission
	require.NoError(t, db.Where("id = ?", p.ID).First(&row).Error)
	assert.Equal(t, "ts-origin", row.Title, "校验拒绝应零写")
	assert.Equal(t, int8(1), row.State, "校验拒绝应零写")

	// 边界放行：1 字与 64 字
	_, err = svc.Modify(ctx, p.ID, &ModifyPermissionRequest{Title: "名", State: 1})
	require.NoError(t, err)
	_, err = svc.Modify(ctx, p.ID, &ModifyPermissionRequest{Title: strings.Repeat("字", 64), State: 1})
	require.NoError(t, err)

	// 合法：全量替换 title+state，写后失效权限集缓存
	require.NoError(t, core.InvalidatePermSet(ctx)) // 预置版本号键（miss 初始化），比较窗口不受影响
	verBefore, ok := permVerOf(t, ctx)
	require.True(t, ok, "预置失效后版本号键应存在")
	modified, err := svc.Modify(ctx, p.ID, &ModifyPermissionRequest{Title: "改名后", State: 0})
	require.NoError(t, err)
	assert.Equal(t, "改名后", modified.Title)
	assert.Equal(t, int8(0), modified.State)
	require.NoError(t, db.Where("id = ?", p.ID).First(&row).Error)
	assert.Equal(t, "改名后", row.Title)
	assert.Equal(t, int8(0), row.State)

	verAfter, ok := permVerOf(t, ctx)
	require.True(t, ok, "写后失效应落新版本号键")
	assert.Greater(t, verAfter, verBefore, "写路径应失效权限集缓存（版本号 bump）")
}

// TestPermissionModifyTitleWhitespace 名称去首尾空白校验：纯空白标题（空格/制表/
// 换行）视同空标题 → 101030 零写；带首尾空白的合法标题去空白后落库并回显；
// 长度按去空白后的 rune 数计（65 字两侧加空白仍拒、64 字两侧加空白放行）。
func TestPermissionModifyTitleWhitespace(t *testing.T) {
	setupPermModify(t)
	ctx := context.Background()
	svc := new(Service)
	db, _ := global.Database().Get(dao.DBName())

	p := &model.Permission{Type: attr.PermissionTypeAPI, Title: "ws-origin", Method: "GET", Path: "/perm-modify/ws", State: 1}
	require.NoError(t, db.Create(p).Error)

	// 纯空白 → 101030，零写
	for _, blank := range []string{" ", "   ", "\t\n"} {
		_, err := svc.Modify(ctx, p.ID, &ModifyPermissionRequest{Title: blank, State: 1})
		assert.True(t, xerror.IsErrorCode(err, ecode.PermissionTitleInvalid.Code()), "纯空白 title %q 应拒绝，got %v", blank, err)
	}
	var row model.Permission
	require.NoError(t, db.Where("id = ?", p.ID).First(&row).Error)
	assert.Equal(t, "ws-origin", row.Title, "校验拒绝应零写")

	// 带首尾空白：去空白后落库，响应实体回显去空白值
	modified, err := svc.Modify(ctx, p.ID, &ModifyPermissionRequest{Title: "  合法  ", State: 1})
	require.NoError(t, err)
	assert.Equal(t, "合法", modified.Title, "响应实体为去空白后的标题")
	require.NoError(t, db.Where("id = ?", p.ID).First(&row).Error)
	assert.Equal(t, "合法", row.Title, "落库为去空白后的标题")

	// 长度按去空白后的 rune 数计
	_, err = svc.Modify(ctx, p.ID, &ModifyPermissionRequest{Title: "  " + strings.Repeat("汉", 65) + "  ", State: 1})
	assert.True(t, xerror.IsErrorCode(err, ecode.PermissionTitleInvalid.Code()), "去空白后 65 字应拒绝，got %v", err)
	_, err = svc.Modify(ctx, p.ID, &ModifyPermissionRequest{Title: " " + strings.Repeat("字", 64) + " ", State: 1})
	require.NoError(t, err, "去空白后 64 字应放行")
	require.NoError(t, db.Where("id = ?", p.ID).First(&row).Error)
	assert.Len(t, []rune(row.Title), 64, "落库为去空白后的 64 字")
}

// occupiedLocker 恒被他持的锁桩（TryLock 恒报锁被占）。
type occupiedLocker struct {
	locker.ILocker
}

func (occupiedLocker) TryLock(context.Context, string) error {
	return locker.ErrLockOccupied
}

// TestPermissionSyncOccupied 同步互斥被他持（另一实例同步进行中）：service
// 层将 core.ErrSyncOccupied 映射为 101016，本轮零写入。
func TestPermissionSyncOccupied(t *testing.T) {
	core.SetSyncLockerForTest(func() (locker.ILocker, error) { return occupiedLocker{}, nil })
	t.Cleanup(func() { core.SetSyncLockerForTest(nil) })

	_, err := new(Service).Sync(context.Background())
	assert.True(t, xerror.IsErrorCode(err, ecode.SyncOccupied.Code()), "锁被他持应映射 101016，got %v", err)
}
