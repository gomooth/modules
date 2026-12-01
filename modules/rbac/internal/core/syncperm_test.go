package core

import (
	"context"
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

// TestSyncPermissions 路由权限点同步命令（扫 gin 路由表
// 增量 upsert——不删既有、不动绑定；幂等）。
func TestSyncPermissions(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{}))

	cleanup := func() {
		db.Exec("DELETE FROM role_permissions WHERE permission_id IN (SELECT id FROM permissions WHERE path LIKE '/sync-test/%')")
		db.Exec("DELETE FROM permissions WHERE path LIKE '/sync-test/%'")
	}
	cleanup()
	t.Cleanup(cleanup)
	t.Cleanup(registry.ResetForTest)

	// scratch 路由集：两类路由 + 一条权限点不覆盖的
	scratchRegister := func(r *gin.Engine) {
		r.GET("/sync-test/alpha", func(c *gin.Context) {})
		r.POST("/sync-test/beta/:id", func(c *gin.Context) {})
	}

	// 首次同步：建 2 条 API 权限点（注册形态 path）
	stats, err := SyncPermissions(ctx, scratchRegister)
	require.NoError(t, err)
	assert.Equal(t, 2, stats.Created, "首次同步应建 2 条权限点")

	var perms []model.Permission
	require.NoError(t, db.Where("path LIKE ?", "/sync-test/%").Find(&perms).Error)
	assert.Len(t, perms, 2)
	byPath := map[string]model.Permission{}
	for _, p := range perms {
		byPath[p.Path] = p
		assert.Equal(t, attr.PermissionTypeAPI, p.Type)
		assert.Equal(t, int8(1), p.State)
	}
	assert.Equal(t, "GET", byPath["/sync-test/alpha"].Method)
	assert.Equal(t, "POST", byPath["/sync-test/beta/:id"].Method, "参数路由存注册形态")

	// 手工改 title（既有定制保护验证）
	require.NoError(t, db.Model(&model.Permission{}).
		Where("path = ?", "/sync-test/alpha").Update("title", "定制名").Error)

	// 重复同步：零新增、不覆盖 title、不删
	stats, err = SyncPermissions(ctx, scratchRegister)
	require.NoError(t, err)
	assert.Equal(t, 0, stats.Created, "重复同步零新增")

	var alpha model.Permission
	require.NoError(t, db.Where("path = ?", "/sync-test/alpha").First(&alpha).Error)
	assert.Equal(t, "定制名", alpha.Title, "重复同步不覆盖既有定制")

	// 路由缩减（beta 消失）：既有权限点保留（不删语义）
	stats, err = SyncPermissions(ctx, func(r *gin.Engine) {
		r.GET("/sync-test/alpha", func(c *gin.Context) {})
	})
	require.NoError(t, err)
	assert.Equal(t, 0, stats.Created)
	var cnt int64
	require.NoError(t, db.Model(&model.Permission{}).Where("path LIKE ?", "/sync-test/%").Count(&cnt).Error)
	assert.Equal(t, int64(2), cnt, "路由缩减后既有权限点不删（绑定侧自决清理）")

	// 新路由出现：增量 1
	stats, err = SyncPermissions(ctx, func(r *gin.Engine) {
		r.GET("/sync-test/alpha", func(c *gin.Context) {})
		r.POST("/sync-test/beta/:id", func(c *gin.Context) {})
		r.DELETE("/sync-test/gamma", func(c *gin.Context) {})
	})
	require.NoError(t, err)
	assert.Equal(t, 1, stats.Created, "新路由增量 1")
}
