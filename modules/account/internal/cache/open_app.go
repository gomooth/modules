package cache

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/eko/gocache/lib/v4/cache"
	redisstore "github.com/eko/gocache/store/redis/v4"
	"github.com/gomooth/framework/dbcache"
	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/xerror"
	goredis "github.com/redis/go-redis/v9"

	"server-api/internal/global"
	"server-api/modules/account/internal/dao"
	"server-api/modules/account/internal/filter"
	"server-api/modules/account/internal/model"
)

type IOpenAPPCache interface {
	Paginate(ctx context.Context, opt dbquery.IQuery[filter.OpenAPP]) ([]*model.OpenAPP, uint, error)
	First(ctx context.Context, id uint) (*model.OpenAPP, error)
	FirstByAppID(ctx context.Context, appID string) (*model.OpenAPP, error)
	ClearAll(ctx context.Context) error
}

type openAPP struct {
	name string
}

func NewOpenAPP() IOpenAPPCache {
	return &openAPP{
		name: "openApp",
	}
}

func (s *openAPP) getCacher() (dbcache.IDBCache[model.OpenAPP, filter.OpenAPP], error) {
	cacheManager, err := global.StringCacheManager()
	if err != nil {
		return nil, err
	}

	return cacherFor(s.name, cacheManager), nil
}

// 缓存实例单槽记忆：构造含反射与链路 tracer 分配，不在请求热路径重复；
// 缓存管理器启动期装配后进程内恒定，以实例指针判别，命名空间或管理器
// 变了才重建。
var (
	cacherMu      sync.Mutex
	cacherName    string
	cacherManager *cache.Cache[string]
	cacherInst    dbcache.IDBCache[model.OpenAPP, filter.OpenAPP]
)

// cacherFor 返回（命名空间，缓存管理器实例）对应的缓存实例：命中记忆则
// 复用，未记忆或任一要素变化才重建并记忆。
func cacherFor(name string, manager *cache.Cache[string]) dbcache.IDBCache[model.OpenAPP, filter.OpenAPP] {
	cacherMu.Lock()
	defer cacherMu.Unlock()

	if cacherInst == nil || cacherName != name || cacherManager != manager {
		cacherInst = dbcache.New[model.OpenAPP, filter.OpenAPP](
			name,
			manager,
			dbcache.WithExpiration(time.Hour), // 默认15分钟，改成1小时缓存
			// 全清（ClearAll）连带扫删自有 tag 键族（dbcache 按 nil 降级为仅失效自身 tag）
			dbcache.WithTagSweeper(newTagSweeper()),
		)
		cacherName = name
		cacherManager = manager
	}
	return cacherInst
}

// resetOpenAppCacherForTest 清空缓存实例记忆（仅测试用）。
func resetOpenAppCacherForTest() {
	cacherMu.Lock()
	defer cacherMu.Unlock()

	cacherName = ""
	cacherManager = nil
	cacherInst = nil
}

// newTagSweeper 构造 OpenAPP 全清时的 tag 键族扫删闭包：取缓存存储 redis
// 客户端（cache 连接——tag 键所在键空间，与主 Redis 可分库，不能用 default
// 连接否则分库部署下扫错库静默空转）；不可用时返回 nil（dbcache
// 侧按未注入降级为仅失效自身 tag）并告警（缓存实例进程内复用，构造至多
// 一次，不会刷屏）；成功返回按客户端扫删的闭包（与缓存 store 同库同实例，
// 键空间天然对齐）。
func newTagSweeper() func(ctx context.Context, tagPrefix string) error {
	rdb, err := global.Redis().Get(global.RedisCache)
	if err != nil {
		slog.Warn("openApp cache tag sweep degraded: cache redis unavailable, clear-all only invalidates own tag",
			"err", err)
		return nil
	}
	return newRedisTagSweeper(rdb)
}

// newRedisTagSweeper 构造按 redis 客户端扫删 tag 键族的闭包（客户端注入缝：
// 测试可注入 miniredis 实例直验键级行为）。扫删键集合双模式收窄——精确键
// gocache_tag_<tagPrefix> ∪ 冒号前缀键 gocache_tag_<tagPrefix>:*：只扫宽
// 前缀会在实例名互为前缀时（如 openApp 与 openApp2）连带兄弟实例键族；
// 逐键 SMembers 收集成员数据键，连同 tag 集合键一并 DEL。
func newRedisTagSweeper(rdb *goredis.Client) func(ctx context.Context, tagPrefix string) error {
	return func(ctx context.Context, tagPrefix string) error {
		tagKeys := []string{fmt.Sprintf(redisstore.RedisTagPattern, tagPrefix)}
		iter := rdb.Scan(ctx, 0, fmt.Sprintf(redisstore.RedisTagPattern, tagPrefix+":*"), 100).Iterator()
		for key := range iter.Vals(ctx) {
			tagKeys = append(tagKeys, key)
		}
		if err := iter.Err(); err != nil {
			return err
		}

		keys := make([]string, 0, len(tagKeys))
		for _, tagKey := range tagKeys {
			keys = append(keys, tagKey)
			members, err := rdb.SMembers(ctx, tagKey).Result()
			if err != nil {
				return err
			}
			keys = append(keys, members...)
		}
		return rdb.Del(ctx, keys...).Err()
	}
}

func (s *openAPP) Paginate(ctx context.Context, opt dbquery.IQuery[filter.OpenAPP]) ([]*model.OpenAPP, uint, error) {
	cacher, err := s.getCacher()
	if err != nil {
		return nil, 0, err
	}
	return cacher.Paginate(ctx, opt, func(ctx context.Context) ([]*model.OpenAPP, uint, error) {
		return dao.NewOpenAPP().Paginate(ctx, opt)
	})
}

func (s *openAPP) First(ctx context.Context, id uint) (*model.OpenAPP, error) {
	if id == 0 {
		return nil, xerror.New("id error")
	}
	cacher, err := s.getCacher()
	if err != nil {
		return nil, err
	}
	return cacher.First(ctx, id, func(ctx context.Context) (*model.OpenAPP, error) {
		return dao.NewOpenAPP().First(ctx, id)
	})
}

func (s *openAPP) FirstByAppID(ctx context.Context, appID string) (*model.OpenAPP, error) {
	if len(appID) == 0 {
		return nil, xerror.New("id error")
	}
	cacher, err := s.getCacher()
	if err != nil {
		return nil, err
	}
	key := fmt.Sprintf("byAppID:%s", appID)
	result, err := cacher.Remember(ctx, key, func(ctx context.Context) ([]byte, error) {
		record, err := dao.NewOpenAPP().FirstByAppID(ctx, appID)
		if err != nil {
			return nil, err
		}
		return json.Marshal(record)
	})
	if err != nil {
		return nil, err
	}
	var record model.OpenAPP
	if err := json.Unmarshal(result, &record); err != nil {
		return nil, err
	}
	return &record, nil
}

func (s *openAPP) ClearAll(ctx context.Context) error {
	cacher, err := s.getCacher()
	if err != nil {
		return err
	}
	return cacher.Clear(ctx, dbcache.ClearWithAll(true))
}
