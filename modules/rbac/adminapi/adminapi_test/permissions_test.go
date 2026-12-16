package adminapitest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/locker"
	"github.com/gomooth/xerror/xcode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
)

// noOpLocker 进程内空锁桩：TryLock 恒成功、UnLock 空操作。同步端点用例不占真实
// 分布式同步锁——并行跑的包各有同步用例，同键互斥下锁被他持即 101016 偶发。
// locks 记录取锁次数（断言桩确被使用）。
type noOpLocker struct {
	locker.ILocker
	locks int
}

func (s *noOpLocker) TryLock(context.Context, string) error {
	s.locks++
	return nil
}

func (s *noOpLocker) UnLock(context.Context, string) error { return nil }

// TestPermissionSyncEndpoint 权限点同步端点：POST /permissions/sync 把 registry
// 登记的管理端路由真实同步入库（scratch 路由 → created=1），统计五键齐备；
// 重复同步幂等（零新增）。同步互斥经进程内锁桩（不占真实同步锁）。
func TestPermissionSyncEndpoint(t *testing.T) {
	r := superRouter(t)
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())

	lk := &noOpLocker{}
	core.SetSyncLockerForTest(func() (locker.ILocker, error) { return lk, nil })
	t.Cleanup(func() { core.SetSyncLockerForTest(nil) })

	const scratchPath = "/admin/rbac/httptest/synced"
	registry.RegisterRoutes(registry.PortAdmin, func(eng *gin.Engine) {
		eng.GET(scratchPath, func(c *gin.Context) {})
	})
	// scratch 路由显式反注册：登记的是进程内全局 registry，守卫链种子的收尾
	// 也会整表复位——此处显式登记本用例自己的复位，表明意图、不依赖他处收尾
	t.Cleanup(registry.ResetForTest)
	cleanup := func() {
		db.Exec("DELETE FROM permissions WHERE path = ?", scratchPath)
		_ = core.InvalidatePermSet(ctx)
	}
	cleanup()
	t.Cleanup(cleanup)

	code, body := Do(r, http.MethodPost, "/admin/rbac/permissions/sync", nil)
	require.Equal(t, http.StatusOK, code, "sync 应 200，body: %s", body)
	var stats struct {
		Created       int   `json:"created"`
		Updated       int   `json:"updated"`
		Exists        int   `json:"exists"`
		Merged        int64 `json:"merged"`
		MovedBindings int64 `json:"movedBindings"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &stats), "body: %s", body)
	assert.Equal(t, 1, stats.Created, "scratch 路由应被同步入库，body: %s", body)

	var cnt int64
	require.NoError(t, db.Model(&model.Permission{}).
		Where("path = ? AND deleted_at IS NULL", scratchPath).Count(&cnt).Error)
	assert.Equal(t, int64(1), cnt, "权限点应落库")

	// 重复同步幂等：零新增、既有行不动
	code, body = Do(r, http.MethodPost, "/admin/rbac/permissions/sync", nil)
	require.Equal(t, http.StatusOK, code, "重复 sync 应 200，body: %s", body)
	require.NoError(t, json.Unmarshal([]byte(body), &stats), "body: %s", body)
	assert.Equal(t, 0, stats.Created, "重复同步零新增")
	assert.Equal(t, 1, stats.Exists, "重复同步既有行命中")

	assert.Equal(t, 2, lk.locks, "两次同步均经锁桩取锁，不占真实同步锁")
}

// TestPermissionModifyTitleInvalid 权限点编辑校验：PUT /permissions/:id 空
// title → 400 101030，且零写（标题保持原值）。
func TestPermissionModifyTitleInvalid(t *testing.T) {
	r := superRouter(t)
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Permission{}))

	cleanup := func() {
		db.Exec("DELETE FROM permissions WHERE path = '/admin/rbac/httptest/perm-edit'")
		_ = core.InvalidatePermSet(context.Background())
	}
	cleanup()
	t.Cleanup(cleanup)

	p := &model.Permission{
		Type: attr.PermissionTypeAPI, Title: "httptest-perm-edit",
		Method: http.MethodGet, Path: "/admin/rbac/httptest/perm-edit", State: 1,
	}
	require.NoError(t, dao.NewPermission().Create(ctx, p))

	code, body := Do(r, http.MethodPut, fmt.Sprintf("/admin/rbac/permissions/%d", p.ID),
		map[string]any{"title": "", "state": 1})
	assertBizError(t, code, body, http.StatusBadRequest, ecode.PermissionTitleInvalid.Code())

	var row model.Permission
	require.NoError(t, db.Where("id = ?", p.ID).First(&row).Error)
	assert.Equal(t, "httptest-perm-edit", row.Title, "校验拒绝应零写")
}

// TestPermissionPaginateLimitCap 权限点列表单页上限 500：limit=501 → 400。
func TestPermissionPaginateLimitCap(t *testing.T) {
	r := superRouter(t)

	code, body := Do(r, http.MethodGet, "/admin/rbac/permissions?limit=501", nil)
	assertBizError(t, code, body, http.StatusBadRequest, xcode.RequestParamError.Code())
}
