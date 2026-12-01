package core

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/eko/gocache/lib/v4/cache"
	"github.com/eko/gocache/lib/v4/store"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
)

// RoleSuper 超管角色保留名（种子角色，全权短路语义）。
const RoleSuper = "super"

// 权限集缓存键（版本号失效形态——写路径 bump ver 即全失效，免键扫描）：
//
//	rbac:perm:ver           版本号（string 计数，miss 初始化为 1）
//	rbac:perm:{ver}:{uid}   用户权限点集（json 序列化，TTL 10min）
const (
	permVerKeyPrefix = "rbac:perm:ver"
	permSetKeyFormat = "rbac:perm:%s:%d"
	rolesKeyFormat   = "rbac:roles:%s:%d"
	permSetTTL       = 10 * time.Minute
)

// PermSetOf 用户权限点集：Cache 可用时经版本号缓存（命中免查库）；Cache
// 未启用或读写失败时**降级直查**（授权链不得因组件未启用而 500——spec
// §6.2 显式豁免；降级语义。
func PermSetOf(ctx context.Context, userID uint) ([]model.Permission, error) {
	cacher, err := global.StringCacheManager()
	if err != nil {
		return dao.NewPermission().PermissionsOfUser(ctx, userID)
	}

	ver := permVersion(ctx, cacher)
	key := fmt.Sprintf(permSetKeyFormat, ver, userID)

	if raw, err := cacher.Get(ctx, key); err == nil && raw != "" {
		var perms []model.Permission
		if json.Unmarshal([]byte(raw), &perms) == nil {
			return perms, nil
		}
		// 反序列化失败（结构演进等）：落直查重建
	}

	perms, err := dao.NewPermission().PermissionsOfUser(ctx, userID)
	if err != nil {
		return nil, err
	}

	if data, err := json.Marshal(perms); err == nil {
		if err := cacher.Set(ctx, key, string(data), store.WithExpiration(permSetTTL)); err != nil {
			slog.WarnContext(ctx, "rbac: permset cache write failed (fallback to direct query)", "key", key, "err", err)
		}
	}
	return perms, nil
}

// RolesOfUserCached 用户启用角色集（缓存键与权限集同版本号——InvalidatePermSet
// 的 bump 同时失效两者；Cache 未启用降级直查）。permcheck 的 super 短路判定
// 与登录闸共享本缓存（避免每请求直查 join）。
func RolesOfUserCached(ctx context.Context, userID uint) ([]model.Role, error) {
	cacher, err := global.StringCacheManager()
	if err != nil {
		return dao.NewRole().RolesOfUser(ctx, userID)
	}

	ver := permVersion(ctx, cacher)
	key := fmt.Sprintf(rolesKeyFormat, ver, userID)
	if raw, err := cacher.Get(ctx, key); err == nil && raw != "" {
		var roles []model.Role
		if json.Unmarshal([]byte(raw), &roles) == nil {
			return roles, nil
		}
	}

	roles, err := dao.NewRole().RolesOfUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	if data, err := json.Marshal(roles); err == nil {
		_ = cacher.Set(ctx, key, string(data), store.WithExpiration(permSetTTL))
	}
	return roles, nil
}

// InvalidatePermSet 权限集全失效（版本号 bump——角色/绑定/权限点写路径
// 尾部统一调用；Cache 未启用为 no-op）。
func InvalidatePermSet(ctx context.Context) error {
	cacher, err := global.StringCacheManager()
	if err != nil {
		return nil
	}

	ver := permVersion(ctx, cacher)
	next, err := strconv.Atoi(ver)
	if err != nil {
		next = 1
	}
	return cacher.Set(ctx, permVerKeyPrefix, strconv.Itoa(next+1), store.WithExpiration(0))
}

// permVersion 当前版本号（miss 初始化为 1）。
func permVersion(ctx context.Context, cacher *cache.Cache[string]) string {
	if v, err := cacher.Get(ctx, permVerKeyPrefix); err == nil && v != "" {
		return v
	}
	_ = cacher.Set(ctx, permVerKeyPrefix, "1", store.WithExpiration(0))
	return "1"
}
