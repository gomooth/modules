package roles

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
)

// TestReplaceUserRolesConcurrentLastSuperHolder 并发换绑守卫：两个管理员
// 并发各自换掉不同的 super 持有人时，守卫必须在事务内重判——两请求都
// 基于「还有别人」的旧值放行会让系统失去全部有效 super 持有人。
// 修复后并发窗口内至多一个成功、至少一个被拒，落库后仍有有效持有人。
// 断言按「至少一拒」口径：行锁串行化语义依赖驱动（MySQL/PostgreSQL
// FOR UPDATE；sqlite 单写者），不钉死「恰好一成功」。
// 只有 super 持有人才能改动 super 持有人的角色集，故两位持有人互为
// 操作者：各自把**对方**换绑为普通角色（新集合不含 super）。
func TestReplaceUserRolesConcurrentLastSuperHolder(t *testing.T) {
	setupRoles(t)
	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())

	// super 角色启用态（幂等建——种子行可能已在库）
	super := &model.Role{Title: core.RoleSuper, State: 1, DataScope: 1}
	err := db.Where("title = ?", core.RoleSuper).
		Assign(model.Role{State: 1, DataScope: 1}).
		FirstOrCreate(super).Error
	require.NoError(t, err)
	require.NotZero(t, super.ID, "super 角色行必须就位")

	// 两个 super 持有人 701/702；各自被对方换绑为普通角色（新集合不含 super）
	bind := dao.NewRbacUserRole()
	_, err = bind.BindFirstOrCreate(ctx, 701, super.ID)
	require.NoError(t, err)
	_, err = bind.BindFirstOrCreate(ctx, 702, super.ID)
	require.NoError(t, err)

	other, err := new(Service).Create(ctx, &CreateRequest{Title: "svc-roles-conc", State: 1, DataScope: 1})
	require.NoError(t, err)
	newRoles := []uint{other.ID}

	svc := new(Service)
	errs := make([]error, 2)
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	users := []uint{701, 702}
	for i, uid := range users {
		ready.Add(1)
		done.Add(1)
		go func(i int, uid uint) {
			defer done.Done()
			ready.Done()
			<-start
			// 操作者=另一位持有人，目标=uid
			errs[i] = svc.ReplaceUserRoles(context.Background(), users[1-i], uid, newRoles)
		}(i, uid)
	}
	ready.Wait()
	close(start) // 两请求同时进入守卫/写入段
	done.Wait()

	successes := 0
	for i, err := range errs {
		if err == nil {
			successes++
			continue
		}
		t.Logf("user %d 换绑被拒: %v", users[i], err)
	}
	assert.LessOrEqual(t, successes, 1, "并发换掉两个不同的 super 持有人，至多一个放行")
	assert.NotEmpty(t, errs, "两请求都有结果")

	holders, err := dao.NewRbacUserRole().UserIDsOfRole(ctx, super.ID)
	require.NoError(t, err)
	assert.NotEmpty(t, holders, "并发换绑落库后系统仍须有有效 super 持有人")

	// 收尾：清掉并发用例的用户绑定（super 行保留——幂等建不与种子冲突）
	cdb, _ := global.Database().Get(dao.DBName())
	require.NoError(t, cdb.Where("user_id IN ?", users).Delete(&model.RbacUserRole{}).Error)
}
