package core

import (
	"context"
	"encoding/json"
	"fmt"

	"log/slog"

	"github.com/eko/gocache/lib/v4/cache"
	"github.com/eko/gocache/lib/v4/store"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
)

// 菜单缓存键（版本号失效与权限集/角色集同键空间——菜单/绑定写路径已统一
// 挂 InvalidatePermSet，版本 bump 即全失效）：
//
//	rbac:menus:tree:{ver}    菜单全树（All 结果，管理面+super 共享）
//	rbac:menus:{ver}:{uid}   用户菜单树（非 super：按角色过滤结果）
const (
	menuTreeKeyFormat = "rbac:menus:tree:%s"
	menuUserKeyFormat = "rbac:menus:%s:%d"
	menuTTL           = permSetTTL
)

// AllMenusCached 启用菜单全集（缓存；Cache 未启用降级直查）。
func AllMenusCached(ctx context.Context) ([]model.Menu, error) {
	cacher, err := global.StringCacheManager()
	if err != nil {
		return dao.NewMenu().All(ctx)
	}
	ver := permVersion(ctx, cacher)
	key := fmt.Sprintf(menuTreeKeyFormat, ver)
	if raw, err := cacher.Get(ctx, key); err == nil && raw != "" {
		var menus []model.Menu
		if json.Unmarshal([]byte(raw), &menus) == nil {
			return menus, nil
		}
	}
	menus, err := dao.NewMenu().All(ctx)
	if err != nil {
		return nil, err
	}
	cacheJSON(ctx, cacher, key, menus)
	return menus, nil
}

// MenusOfUserCached 用户授权菜单（缓存；super/非 super 语义由调用方分发，
// 本函数缓存非 super 的 join 结果；Cache 未启用降级直查）。
func MenusOfUserCached(ctx context.Context, userID uint) ([]model.Menu, error) {
	cacher, err := global.StringCacheManager()
	if err != nil {
		return dao.NewMenu().MenusOfUser(ctx, userID)
	}
	ver := permVersion(ctx, cacher)
	key := fmt.Sprintf(menuUserKeyFormat, ver, userID)
	if raw, err := cacher.Get(ctx, key); err == nil && raw != "" {
		var menus []model.Menu
		if json.Unmarshal([]byte(raw), &menus) == nil {
			return menus, nil
		}
	}
	menus, err := dao.NewMenu().MenusOfUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	cacheJSON(ctx, cacher, key, menus)
	return menus, nil
}

// cacheJSON 序列化缓存写入（写失败降级告警不阻塞读路径）。
func cacheJSON(ctx context.Context, cacher *cache.Cache[string], key string, v any) {
	if data, err := json.Marshal(v); err == nil {
		if err := cacher.Set(ctx, key, string(data), store.WithExpiration(menuTTL)); err != nil {
			slog.WarnContext(ctx, "rbac: menus cache write failed (fallback to direct query)", "key", key, "err", err)
		}
	}
}
