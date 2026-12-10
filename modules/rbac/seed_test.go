package rbac

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
)

// TestSeedSuperIdempotent 超管种子幂等：两轮执行后
// super 角色恰一行、ID=1 绑定恰一行（FirstOrCreate 语义）。
func TestSeedSuperIdempotent(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{}))

	cleanup := func() {
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id = 1")
		// super 是跨测试共享保留角色：仅当无任何绑定残留时才删——并行包
		// 测试各自只清自己的绑定，最后清空绑定的一方顺带完成角色清理
		// （无条件互删会竞态删掉对方断言依赖的行）。
		db.Exec("DELETE FROM roles WHERE title = 'super' AND NOT EXISTS (SELECT 1 FROM rbac_user_roles WHERE role_id = roles.id)")
	}
	cleanup()
	t.Cleanup(cleanup)
	ensureAccountSuperHolder(t, 1, true)

	require.NoError(t, SeedSuper(ctx))
	require.NoError(t, SeedSuper(ctx)) // 幂等：重复启动语义

	var roleCount, bindCount int64
	require.NoError(t, db.Model(&model.Role{}).Where("title = ?", "super").Count(&roleCount).Error)
	require.NoError(t, db.Model(&model.RbacUserRole{}).Where("user_id = 1").Count(&bindCount).Error)
	assert.Equal(t, int64(1), roleCount, "super 角色两轮后恰一行")
	assert.Equal(t, int64(1), bindCount, "ID=1 绑定两轮后恰一行")

	// 种子角色语义：启用态 + 全部数据范围
	var super model.Role
	require.NoError(t, db.Where("title = ?", "super").First(&super).Error)
	assert.Equal(t, int8(1), super.State)
}

// TestAdminLoginGate 登录闸行为（持任一有效角色=准许；
// 无绑定=拒绝；查询即真裁决（fail-secure 语义由调用方错误路径保证——
// 查库失败按 false 折叠在实现内）。
func TestAdminLoginGate(t *testing.T) {
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Permission{}, &model.RolePermission{}, &model.RbacUserRole{}))

	cleanup := func() {
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id IN (501, 502)")
		db.Exec("DELETE FROM roles WHERE title = 'seed-gate-a'")
	}
	cleanup()
	t.Cleanup(cleanup)

	role := &model.Role{Title: "seed-gate-a", State: 1}
	require.NoError(t, dao.NewRole().Create(ctx, role))
	require.NoError(t, dao.NewRbacUserRole().Creates(ctx, []*model.RbacUserRole{{UserID: 501, RoleID: role.ID}}))

	assert.True(t, adminLoginGate(ctx, 501), "持任一有效角色应准许登录 admin")
	assert.False(t, adminLoginGate(ctx, 502), "无绑定用户应拒绝")
}
