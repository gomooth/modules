package core

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
)

// TestAdminAPIPath 剥管理端端口段：目录隔离的挂载路径含 /admin 前缀，归属
// 解析器入参统一为剥离端口段的路径；无端口段（域名隔离形态）原样返回。恰为
// "/admin"（无尾斜杠）不是「端口段 + 空路径」——端口段只认 "/admin/" 前缀
// （后随业务路径）；域名隔离形态下挂在路由根的 "/admin" 是业务路径，原样返回
// （剥成空串会让归属解析无从对应菜单路径）。
func TestAdminAPIPath(t *testing.T) {
	assert.Equal(t, "/rbac/roles", AdminAPIPath("/admin/rbac/roles"))
	assert.Equal(t, "/rbac/roles", AdminAPIPath("/rbac/roles"))
	assert.Equal(t, "/admin", AdminAPIPath("/admin"), "恰为 /admin 不是端口段前缀，原样返回")
}

// TestSyncResolvesMenuIDWithResolver 同步建行的归属解析：注入解析器后新建
// 权限点带归属；未注入保持未解析（NULL）；选项覆盖优先于包级登记；解析器
// 命中映射但菜单缺行静默落 NULL（不报错）。
func TestSyncResolvesMenuIDWithResolver(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Permission{}, &model.Menu{}))

	cleanup := func() {
		db.Exec("DELETE FROM permissions WHERE path LIKE '/admin/x/%' OR path LIKE '/admin/y/%' OR path LIKE '/admin/z/%' OR path LIKE '/admin/w/%'")
		db.Exec("DELETE FROM menus WHERE path IN ('/x', '/y', '/z')")
	}
	cleanup()
	t.Cleanup(cleanup)
	t.Cleanup(func() { SetMenuResolver(nil) })

	menu := &model.Menu{ParentID: 0, Title: "x", Type: attr.MenuTypePage, Path: "/x", Sort: 1, State: 1}
	require.NoError(t, db.Create(menu).Error)

	// 注入解析器（包级登记——生产装配路径）：/x/list → 菜单 /x
	SetMenuResolver(func(apiPath string) (string, bool) {
		if apiPath == "/x/list" {
			return "/x", true
		}
		return "", false
	})
	_, err := SyncPermissions(ctx, func(r *gin.Engine) {
		r.GET("/admin/x/list", func(c *gin.Context) {})
	})
	require.NoError(t, err)

	// 每次以全新结构体查询（复用带主键的结构体会被 gorm 追加 id 条件）
	permByPath := func(path string) model.Permission {
		var p model.Permission
		require.NoError(t, db.Where("path = ?", path).First(&p).Error)
		return p
	}

	p := permByPath("/admin/x/list")
	require.NotNil(t, p.MenuID, "解析命中应写入归属菜单 id")
	assert.Equal(t, menu.ID, *p.MenuID)

	// 未注入解析器 → 归属保持未解析
	SetMenuResolver(nil)
	_, err = SyncPermissions(ctx, func(r *gin.Engine) {
		r.GET("/admin/y/list", func(c *gin.Context) {})
	})
	require.NoError(t, err)
	p = permByPath("/admin/y/list")
	assert.Nil(t, p.MenuID, "未注入解析器应保持未解析")

	// 选项覆盖优先于包级登记（用例内覆盖）：登记解析器恒不命中，选项解析器命中
	SetMenuResolver(func(apiPath string) (string, bool) { return "", false })
	_, err = SyncPermissions(ctx, func(r *gin.Engine) {
		r.GET("/admin/z/list", func(c *gin.Context) {})
	}, WithMenuResolver(func(apiPath string) (string, bool) {
		if apiPath == "/z/list" {
			return "/x", true
		}
		return "", false
	}))
	require.NoError(t, err)
	p = permByPath("/admin/z/list")
	require.NotNil(t, p.MenuID, "选项解析器应优先于包级登记值")
	assert.Equal(t, menu.ID, *p.MenuID)

	// 解析器命中映射但菜单缺行 → 归属落 NULL 且不报错
	_, err = SyncPermissions(ctx, func(r *gin.Engine) {
		r.GET("/admin/w/list", func(c *gin.Context) {})
	}, WithMenuResolver(func(apiPath string) (string, bool) {
		if apiPath == "/w/list" {
			return "/missing", true
		}
		return "", false
	}))
	require.NoError(t, err)
	p = permByPath("/admin/w/list")
	assert.Nil(t, p.MenuID, "菜单缺行应静默落 NULL")
}

// TestResolvePermissionMenusBackfillRules 启动补解析规则：路由驱动（路由已
// 消失的行不动）、只回填 NULL（已钉 0 与已归属绝不动）、页面入口点跳过
// （归属随页面）、映射命中但菜单缺行告警并保持未解析。
func TestResolvePermissionMenusBackfillRules(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Permission{}, &model.Menu{}))

	cleanup := func() {
		db.Exec("DELETE FROM permissions WHERE path LIKE '/admin/bf/%'")
		db.Exec("DELETE FROM menus WHERE path LIKE '/bf-%'")
	}
	cleanup()
	t.Cleanup(cleanup)
	t.Cleanup(registry.ResetForTest)
	t.Cleanup(func() { SetMenuResolver(nil) })

	mkPerm := func(path string, menuID *uint) model.Permission {
		p := model.Permission{Type: attr.PermissionTypeAPI, Title: "bf", Method: "GET", Path: path, State: 1, MenuID: menuID}
		require.NoError(t, db.Create(&p).Error)
		return p
	}

	menuA := &model.Menu{ParentID: 0, Title: "bf-a", Type: attr.MenuTypePage, Path: "/bf-a", Sort: 1, State: 1}
	require.NoError(t, db.Create(menuA).Error)

	mkPerm("/admin/bf/a", nil)    // 路由存在且解析命中 → 回填
	mkPerm("/admin/bf/gone", nil) // 路由已消失 → 不动
	pinZero := uint(0)
	mkPerm("/admin/bf/c", &pinZero) // 已钉未归属 → 不动
	d := mkPerm("/admin/bf/d", nil) // 页面入口点（菜单 permission_id 指向）→ 跳过
	mkPerm("/admin/bf/e", nil)      // 映射命中但菜单缺行 → 告警保持 NULL
	require.NoError(t, db.Create(&model.Menu{ParentID: 0, Title: "bf-d", Type: attr.MenuTypePage,
		Path: "/bf-d", PermissionID: d.ID, Sort: 1, State: 1}).Error)

	// scratch 管理端路由：b 的路由不挂（已消失）；c 非 NULL 本就不取
	registry.RegisterRoutes(registry.PortAdmin, func(r *gin.Engine) {
		r.GET("/admin/bf/a", func(c *gin.Context) {})
		r.GET("/admin/bf/d", func(c *gin.Context) {})
		r.GET("/admin/bf/e", func(c *gin.Context) {})
	})

	SetMenuResolver(func(apiPath string) (string, bool) {
		switch apiPath {
		case "/bf/a", "/bf/d":
			return "/bf-a", true
		case "/bf/e":
			return "/bf-missing", true
		}
		return "", false
	})

	// 捕获告警：映射命中但菜单缺行必须告警——静默丢归属会掩盖映射表漂移
	var logs bytes.Buffer
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prevLogger) })

	require.NoError(t, ResolvePermissionMenus(ctx))

	// 每次以全新结构体查询（复用带主键的结构体会被 gorm 追加 id 条件）
	permByPath := func(path string) model.Permission {
		var p model.Permission
		require.NoError(t, db.Where("path = ?", path).First(&p).Error)
		return p
	}

	got := permByPath("/admin/bf/a")
	require.NotNil(t, got.MenuID)
	assert.Equal(t, menuA.ID, *got.MenuID, "路由存在且解析命中应回填")

	got = permByPath("/admin/bf/gone")
	assert.Nil(t, got.MenuID, "路由已消失的行不动")

	got = permByPath("/admin/bf/c")
	require.NotNil(t, got.MenuID)
	assert.Equal(t, uint(0), *got.MenuID, "已钉未归属（0）绝不动")

	got = permByPath("/admin/bf/d")
	assert.Nil(t, got.MenuID, "页面入口点跳过（归属随页面）")

	got = permByPath("/admin/bf/e")
	assert.Nil(t, got.MenuID, "菜单缺行保持未解析")
	assert.Contains(t, logs.String(), "/bf-missing", "映射命中但菜单缺行应告警")
}
