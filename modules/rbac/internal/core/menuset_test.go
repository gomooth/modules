package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/eko/gocache/lib/v4/cache"
	"github.com/eko/gocache/lib/v4/store"
	redisstore "github.com/eko/gocache/store/redis/v4"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
)

// TestStringCacherOverrideServesMenusTree 缓存覆盖注入：stringCacher 覆盖非
// nil 时取覆盖实例——菜单树键与版本号键落在覆盖存储（miniredis），版本号
// 失效（InvalidatePermSet bump）经覆盖生效；平台 Cache 组件未启用形态下
// 缓存路径同样可验证。
func TestStringCacherOverrideServesMenusTree(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	SetStringCacheOverrideForTest(cache.New[string](
		redisstore.NewRedis(client, store.WithExpiration(15*time.Minute))))
	t.Cleanup(func() { SetStringCacheOverrideForTest(nil) })

	ctx := context.Background()
	db, _ := global.Database().Get(dao.DBName())
	// 自持迁移：本包用例需要菜单表（包级 TestMain 不跑模块迁移——internal
	// 包不得 import 根包，表结构按 model 即 DDL 权威自建）
	require.NoError(t, db.AutoMigrate(&model.Menu{}))
	var menuFloor uint
	db.Raw("SELECT COALESCE(MAX(id), 0) FROM menus").Scan(&menuFloor)
	t.Cleanup(func() { db.Exec("DELETE FROM menus WHERE id > ?", menuFloor) })

	probe := &model.Menu{Title: "缓存覆盖探针目录", Type: attr.MenuTypeDirectory, Sort: 1, State: 1}
	require.NoError(t, dao.NewMenu().Create(ctx, probe))

	menus, err := AllMenusCached(ctx)
	require.NoError(t, err)
	require.True(t, containsMenu(menus, probe.ID), "探针目录应在启用全集")

	// 覆盖在服务的证据：版本号键与全树键落在 miniredis（非平台 Cache 存储）
	require.True(t, mr.Exists(permVerKeyPrefix), "版本号键应写入覆盖缓存")
	treeKeyHit := false
	for _, k := range mr.Keys() {
		if strings.HasPrefix(k, "rbac:menus:tree:") {
			treeKeyHit = true
		}
	}
	require.True(t, treeKeyHit, "菜单全树键应写入覆盖缓存")

	// 缓存期读旧值：绕过 dao 停用探针（库已变，缓存未失效）
	require.NoError(t, db.Model(&model.Menu{}).Where("id = ?", probe.ID).Update("state", 0).Error)
	menus, err = AllMenusCached(ctx)
	require.NoError(t, err)
	assert.True(t, containsMenu(menus, probe.ID), "缓存命中期应返回旧全集（停用未生效）")

	// 失效（版本号 bump 经覆盖写入）后直查新值
	require.NoError(t, InvalidatePermSet(ctx))
	menus, err = AllMenusCached(ctx)
	require.NoError(t, err)
	assert.False(t, containsMenu(menus, probe.ID), "失效后应直查新全集（停用退出）")
}

// containsMenu 探针断言辅助：集合内是否存在指定 id 的菜单行。
func containsMenu(menus []model.Menu, id uint) bool {
	for _, m := range menus {
		if m.ID == id {
			return true
		}
	}
	return false
}
