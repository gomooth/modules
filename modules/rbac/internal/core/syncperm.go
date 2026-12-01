package core

import (
	"context"
	"fmt"

	"github.com/gin-gonic/gin"

	"server-api/internal/registry"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
)

// SyncStats 同步命令统计。
type SyncStats struct {
	Created int // 新建权限点数
	Exists  int // 既有命中数（不动）
}

// SyncPermissions 路由权限点同步（命令 rbac:sync-permissions 的实现体）：
// 以 scratch gin 引擎挂载全部管理端路由（调用方传挂载闭包），遍历路由表
// 的（method, 注册形态 path）对 permissions 表做增量 upsert——
//   - 不存在 → 建（type=API、state=1、title=method+path 缺省）
//   - 已存在 → 不动（含手工定制 title/启停）
//   - 路由消失 → 既有权限点保留（绑定侧自决清理）
//
// 尾部统一失效权限集缓存。
func SyncPermissions(ctx context.Context, mount func(*gin.Engine)) (*SyncStats, error) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	mount(router)

	stats := &SyncStats{}
	permDAO := dao.NewPermission()

	for _, r := range router.Routes() {
		existing, err := permDAO.FirstByAPIPoint(ctx, r.Method, r.Path)
		if err == nil && existing != nil {
			stats.Exists++
			continue
		}

		if err := permDAO.Create(ctx, &model.Permission{
			Type:   attr.PermissionTypeAPI,
			Title:  fmt.Sprintf("%s %s", r.Method, r.Path),
			Method: r.Method,
			Path:   r.Path,
			State:  1,
		}); err != nil {
			return stats, err
		}
		stats.Created++
	}

	if err := InvalidatePermSet(ctx); err != nil {
		return stats, err
	}
	return stats, nil
}

// MountAdminRoutes 管理端全路由挂载闭包（同步命令用：把 registry 登记的
// admin 端口路由全部挂上 scratch 引擎——含本模块自身登记的路由）。
func MountAdminRoutes(router *gin.Engine) {
	for _, mount := range registry.Routes(registry.PortAdmin) {
		mount(router)
	}
}
