package rbac

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/account"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"

	"gorm.io/gorm"
)

// healDB 测试库句柄。
func healDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, _ := global.Database().Get(dao.DBName())
	return db
}

// ensureAccountSuperHolder 账号侧持有事实：account facade 换替身（持有
// 判定只看 hold 与 userID，不落账号侧表；hold=false 即不持）。
func ensureAccountSuperHolder(t *testing.T, userID uint, hold bool) {
	t.Helper()
	orig := account.Facade
	account.Facade = superHolderStub{holder: userID, hold: hold}
	t.Cleanup(func() { account.Facade = orig })
}

// superHolderStub 测试替身：只覆写 HasAnyRole（种子纠正的持有事实入口）。
type superHolderStub struct {
	account.IFacade
	holder uint
	hold   bool
}

func (s superHolderStub) HasAnyRole(_ context.Context, userID int64, _ ...string) (bool, error) {
	return s.hold && uint(userID) == s.holder, nil
}

// setSuperConfig 注入 [modules.rbac] 私有配置（heal 开关 + 入口账号）。
func setSuperConfig(t *testing.T, heal bool, superUserID uint) {
	t.Helper()
	if config.Current().Modules == nil {
		config.Current().Modules = map[string]config.ModuleConfig{}
	}
	modules := config.Current().Modules
	old, had := modules["rbac"]
	mc := old
	if mc.Extras == nil {
		mc.Extras = map[string]interface{}{}
	}
	mc.Extras["heal_super_role"] = heal
	mc.Extras["super_user_id"] = superUserID
	modules["rbac"] = mc
	t.Cleanup(func() {
		if had {
			modules["rbac"] = old
		} else {
			delete(modules, "rbac")
		}
	})
}

// bootSuperSeed 按 bootstrap 同款顺序执行启动钩子（registry.BootHooks
// 循环；任一出错即返回——启动失败形态）。
func bootSuperSeed(t *testing.T) error {
	t.Helper()
	registry.ResetForTest()
	t.Cleanup(registry.ResetForTest)
	registry.RegisterBootHook(SeedSuper)
	for _, hook := range registry.BootHooks() {
		if err := hook(context.Background()); err != nil {
			return err
		}
	}
	return nil
}

// cleanSuperState 清空 super 角色与本测试入口账号绑定（含软删行）。
func cleanSuperState(t *testing.T, userIDs ...uint) {
	t.Helper()
	db := healDB(t)
	for _, uid := range userIDs {
		db.Exec("DELETE FROM rbac_user_roles WHERE user_id = ?", uid)
	}
	db.Exec("DELETE FROM roles WHERE title = 'super'")
	_ = core.InvalidatePermSet(context.Background())
}

// superRowUnscoped 取 super 行（含软删）。
func superRowUnscoped(t *testing.T) *model.Role {
	t.Helper()
	var r model.Role
	require.NoError(t, healDB(t).Unscoped().Where("title = 'super'").First(&r).Error)
	return &r
}

// validBindCount uid 的有效绑定数（deleted_at IS NULL）。
func validBindCount(t *testing.T, uid uint) int64 {
	t.Helper()
	var cnt int64
	require.NoError(t, healDB(t).Model(&model.RbacUserRole{}).
		Where("user_id = ?", uid).Count(&cnt).Error)
	return cnt
}

// seedLiveSuper 建一个启用 super 行并绑定 uid（各纠正情形的起点）。
func seedLiveSuper(t *testing.T, uid uint) uint {
	t.Helper()
	super := &model.Role{Title: core.RoleSuper, State: 1, DataScope: attr.DataScopeAll}
	require.NoError(t, dao.NewRole().Create(context.Background(), super))
	_, berr := dao.NewRbacUserRole().BindFirstOrCreate(context.Background(), uid, super.ID)
	require.NoError(t, berr)
	return super.ID
}

// TestHealRestoreSoftDeletedSuper 软删后启动：行复活（同 id、state=1）
// 而非新建——新建必撞标题唯一索引（启动失败回归锚）。
func TestHealRestoreSoftDeletedSuper(t *testing.T) {
	const uid = uint(1)
	setSuperConfig(t, true, uid)
	ensureAccountSuperHolder(t, uid, true)
	cleanSuperState(t, uid)
	t.Cleanup(func() { cleanSuperState(t, uid) })

	id := seedLiveSuper(t, uid)
	healDB(t).Exec("UPDATE roles SET deleted_at = ? WHERE id = ?", time.Now(), id)

	require.NoError(t, bootSuperSeed(t), "软删行占用唯一标题时启动必须走复活而非新建")

	row := superRowUnscoped(t)
	assert.Equal(t, id, row.ID, "应复活原软删行而非新建")
	assert.False(t, row.DeletedAt.Valid, "软删标记应清空")
	assert.EqualValues(t, 1, row.State, "复活行应为启用态")
}

// TestHealReEnableDisabledSuper 停用后启动：state 回 1 且授权链可见
// （缓存未启用档降级直查，等价验证失效后重查路径）。
func TestHealReEnableDisabledSuper(t *testing.T) {
	const uid = uint(1)
	setSuperConfig(t, true, uid)
	ensureAccountSuperHolder(t, uid, true)
	cleanSuperState(t, uid)
	t.Cleanup(func() { cleanSuperState(t, uid) })

	id := seedLiveSuper(t, uid)
	healDB(t).Exec("UPDATE roles SET state = 0 WHERE id = ?", id)

	require.NoError(t, bootSuperSeed(t))

	row := superRowUnscoped(t)
	assert.EqualValues(t, 1, row.State, "停用角色启动后应回启用态")

	roles, err := core.RolesOfUserCached(context.Background(), uid)
	require.NoError(t, err)
	found := false
	for _, r := range roles {
		if r.Title == core.RoleSuper {
			found = true
		}
	}
	assert.True(t, found, "纠正后授权链应重新可见 super 角色")
}

// TestHealRestoreBinding 绑定被软删后启动：有效绑定重建。
func TestHealRestoreBinding(t *testing.T) {
	const uid = uint(1)
	setSuperConfig(t, true, uid)
	ensureAccountSuperHolder(t, uid, true)
	cleanSuperState(t, uid)
	t.Cleanup(func() { cleanSuperState(t, uid) })

	id := seedLiveSuper(t, uid)
	healDB(t).Exec("UPDATE rbac_user_roles SET deleted_at = ? WHERE user_id = ? AND role_id = ?", time.Now(), uid, id)
	require.EqualValues(t, 0, validBindCount(t, uid), "前置：绑定已软删")

	require.NoError(t, bootSuperSeed(t))
	assert.EqualValues(t, 1, validBindCount(t, uid), "启动后有效绑定应重建")
}

// TestHealSkipWhenAccountNotHolder 入口账号在账号模块不持 super：
// 不绑定（告警留档走日志——捕获到缓冲断言留痕，行为面以绑定数断言）。
func TestHealSkipWhenAccountNotHolder(t *testing.T) {
	logs := captureLogs(t)
	const uid = uint(1)
	setSuperConfig(t, true, uid)
	ensureAccountSuperHolder(t, uid, false)
	cleanSuperState(t, uid)
	t.Cleanup(func() { cleanSuperState(t, uid) })

	require.NoError(t, bootSuperSeed(t), "入口账号不持 super 只告警，不得启动失败")

	assert.EqualValues(t, 0, validBindCount(t, uid), "不满足账号持有事实不得绑定")
	assert.NotNil(t, superRowUnscoped(t), "super 角色行本身仍应确保存在")
	assert.True(t, logHas(logs, "WARN", "未持有 super 角色"), "跳过绑定须告警留痕")
}

// TestHealDisabledWarnsOnly 开关关闭：既有 super 停用只告警不修复（告警捕获到
// 缓冲断言留痕）。
func TestHealDisabledWarnsOnly(t *testing.T) {
	logs := captureLogs(t)
	const uid = uint(1)
	setSuperConfig(t, false, uid)
	ensureAccountSuperHolder(t, uid, true)
	cleanSuperState(t, uid)
	t.Cleanup(func() { cleanSuperState(t, uid) })

	id := seedLiveSuper(t, uid)
	healDB(t).Exec("UPDATE roles SET state = 0 WHERE id = ?", id)

	require.NoError(t, bootSuperSeed(t))

	row := superRowUnscoped(t)
	assert.EqualValues(t, 0, row.State, "开关关闭不得修复停用态")
	assert.True(t, logHas(logs, "WARN", "纠正开关关闭"), "只告警不修复须告警留痕")
}

// TestHealOffStillCreatesMissingSuper 开关关闭但 super 完全不存在：
// 新建并绑定不受开关控制（首启必须能出 super）。
func TestHealOffStillCreatesMissingSuper(t *testing.T) {
	const uid = uint(1)
	setSuperConfig(t, false, uid)
	ensureAccountSuperHolder(t, uid, true)
	cleanSuperState(t, uid)
	t.Cleanup(func() { cleanSuperState(t, uid) })

	require.NoError(t, bootSuperSeed(t))

	row := superRowUnscoped(t)
	assert.EqualValues(t, 1, row.State, "super 缺失时不受开关控制必须新建")
	assert.EqualValues(t, 1, validBindCount(t, uid), "新建后应绑定入口账号")
}

// TestSuperBootLifecyclePaths 三路径矩阵：种子首启 / 正常重启 /
// 临时停用后重启，全程启动成功（启动失败回归锚）。
func TestSuperBootLifecyclePaths(t *testing.T) {
	const uid = uint(1)
	setSuperConfig(t, true, uid)
	ensureAccountSuperHolder(t, uid, true)
	cleanSuperState(t, uid)
	t.Cleanup(func() { cleanSuperState(t, uid) })

	// 路径一：种子首启（空库）
	require.NoError(t, bootSuperSeed(t), "种子首启必须走通")
	row := superRowUnscoped(t)
	assert.EqualValues(t, 1, row.State)
	assert.EqualValues(t, 1, validBindCount(t, uid))

	// 路径二：正常重启（幂等）
	require.NoError(t, bootSuperSeed(t), "正常重启必须走通")
	var roleCnt int64
	healDB(t).Unscoped().Model(&model.Role{}).Where("title = 'super'").Count(&roleCnt)
	require.EqualValues(t, 1, roleCnt, "重启后 super 恰一行")
	assert.EqualValues(t, 1, validBindCount(t, uid), "重启后有效绑定恰一条")

	// 路径三：临时停用后重启（纠正回启用）
	healDB(t).Exec("UPDATE roles SET state = 0 WHERE title = 'super'")
	require.NoError(t, bootSuperSeed(t), "临时停用后重启必须走通（不得启动失败）")
	assert.EqualValues(t, 1, superRowUnscoped(t).State, "重启后应纠正回启用态")
}
