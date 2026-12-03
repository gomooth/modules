package global

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/eko/gocache/lib/v4/cache"
	"github.com/eko/gocache/lib/v4/store"
	redisstore "github.com/eko/gocache/store/redis/v4"
	"github.com/gomooth/framework/dbmanager"
	"github.com/gomooth/framework/dbutil"
	"github.com/gomooth/locker"
	"github.com/gomooth/xerror"
	"github.com/redis/go-redis/v9"

	"server-api/internal/config"
	"server-api/internal/database"
	inlocker "server-api/internal/global/internal/locker"
	"server-api/internal/registry"
	"server-api/internal/telemetry"
)

var (
	_redisClient  *redis.Client
	_locker       locker.ILocker
	_cacheManager *cache.Cache[string]

	// _cacheRedisClient 缓存存储 redis 连接（[data.cache].redis——与主 Redis
	// 可分库部署）：需与缓存键空间对齐的消费者（tag 键族扫删等）经
	// CacheRedisClient() 取此实例，而非 RedisClient()
	_cacheRedisClient *redis.Client

	// SessionStoreClient 用户端会话客户端（Redis DB 10）
	SessionStoreClient *redis.Client
	// AdminSessionStoreClient 管理端会话客户端（Redis DB 11）——
	// 端口间键空间隔离：同一用户两端登录互不顶号、Clean 不连坐
	AdminSessionStoreClient *redis.Client
)

func Database() dbmanager.IDatabaseManager {
	return database.Database()
}

// RedisClient redis 实例
func RedisClient() (*redis.Client, error) {
	if _redisClient == nil {
		return nil, xerror.New("redis client is disabled")
	}

	return _redisClient, nil
}

// CacheRedisClient 缓存存储 redis 实例（[data.cache].redis 连接——缓存键
// 空间/tag 键所在库，与主 Redis 可分库）：需与缓存键空间对齐的消费者使用；
// 缓存未启用或非 redis 引擎时返回错误。
func CacheRedisClient() (*redis.Client, error) {
	if _cacheRedisClient == nil {
		return nil, xerror.New("cache redis client is disabled")
	}

	return _cacheRedisClient, nil
}

// Locker 分布式锁
func Locker() (locker.ILocker, error) {
	if _locker == nil {
		return nil, xerror.New("locker is disabled")
	}
	return _locker, nil
}

// StringCacheManager 字符串缓存管理器
func StringCacheManager() (*cache.Cache[string], error) {
	if _cacheManager == nil {
		return nil, xerror.New("cache manager is disabled")
	}
	return _cacheManager, nil
}

func InitDataBase() error {
	if err := initDB(); nil != err {
		return xerror.Wrap(err, "database init failed")
	}

	if err := initLocker(); nil != err {
		return xerror.Wrap(err, "locker init failed")
	}

	if err := initRedis(); nil != err {
		return xerror.Wrap(err, "redis init failed")
	}

	if err := initCache(); nil != err {
		return xerror.Wrap(err, "cache init failed")
	}

	return nil
}

func initDB() error {
	if !config.Current().Data.Persistent.Enabled {
		Log.Debug("database disabled, skip")
		return nil
	}

	for _, db := range config.Current().Data.Persistent.Connects {
		// sqlite 驱动需先确保 dsn 目录存在
		if isSQLiteDriver(db.Driver) {
			dir := filepath.Dir(db.Dsn)
			if dir != "." && dir != "" {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					return xerror.Wrap(err, "create sqlite dir failed")
				}
			}
		}

		// db span 追踪插件：Trace 未启用或 DbSpan 关闭时 GormPlugin 返回 nil，
		// 不注入（WithGORMPlugin 对 nil 亦 no-op，判空使装配意图显式）。
		// 插件持有方言态（Initialize 写 db.system），逐连接独立构造，
		// 避免多连接共享同一实例时 system 串染
		var connectOpts []dbutil.ConnectOption
		if p := telemetry.GormPlugin(); p != nil {
			connectOpts = append(connectOpts, dbutil.WithGORMPlugin(p))
		}

		c, err := dbutil.Connect(&dbutil.Option{
			Name: db.Name,
			Config: &dbutil.ConnectConfig{
				Dsn:         db.Dsn,
				Driver:      db.Driver,
				MaxIdle:     db.MaxIdle,
				MaxOpen:     db.MaxOpen,
				LogMode:     db.LogMode,
				MaxLifeTime: db.MaxLifeTime,
			},
			Logger: Log,
		}, connectOpts...)
		if err != nil {
			return err
		}

		if err := Database().Register(db.Name, c); nil != err {
			return err
		}
	}

	RegisterRelease(func(ctx context.Context) error {
		return Database().CloseAll()
	})

	return nil
}

func initRedis() error {
	if !config.Current().Data.Redis.Enabled {
		Log.Debug("redis disabled, skip")
		return nil
	}

	// redis span 追踪 hook：三个 client 构造后统一挂载。Trace 未启用或
	// RedisSpan 关闭时 RedisHook 返回 nil——AddHook(nil) 会 panic，判空必须
	redisHook := telemetry.RedisHook()

	_redisClient = redis.NewClient(&redis.Options{
		Addr:     config.Current().Data.Redis.Addr,
		Password: config.Current().Data.Redis.Password,
		DB:       config.Current().Data.Redis.DB,
	})
	if redisHook != nil {
		_redisClient.AddHook(redisHook)
	}
	if err := _redisClient.Ping(context.Background()).Err(); nil != err {
		return xerror.Wrap(err, "redis client connect failed")
	}

	// 用户端/管理端会话客户端：DB 隔离实现端口间键空间隔离（默认 user=10、admin=11）
	userSessionDB := config.Current().Server.User.Session.DB
	if userSessionDB == 0 {
		userSessionDB = 10
	}
	adminSessionDB := config.Current().Server.Admin.Session.DB
	if adminSessionDB == 0 {
		adminSessionDB = 11
	}

	SessionStoreClient = redis.NewClient(&redis.Options{
		Addr:     config.Current().Data.Redis.Addr,
		Password: config.Current().Data.Redis.Password,
		DB:       userSessionDB,
	})
	if redisHook != nil {
		SessionStoreClient.AddHook(redisHook)
	}
	if err := SessionStoreClient.Ping(context.Background()).Err(); nil != err {
		return xerror.Wrap(err, "redis client connect failed")
	}

	AdminSessionStoreClient = redis.NewClient(&redis.Options{
		Addr:     config.Current().Data.Redis.Addr,
		Password: config.Current().Data.Redis.Password,
		DB:       adminSessionDB,
	})
	if redisHook != nil {
		AdminSessionStoreClient.AddHook(redisHook)
	}
	if err := AdminSessionStoreClient.Ping(context.Background()).Err(); nil != err {
		return xerror.Wrap(err, "redis client connect failed")
	}

	RegisterRelease(func(ctx context.Context) error {
		var errs []error
		if _redisClient != nil {
			if err := _redisClient.Close(); err != nil {
				errs = append(errs, err)
			}
		}
		if SessionStoreClient != nil {
			if err := SessionStoreClient.Close(); err != nil {
				errs = append(errs, err)
			}
		}
		if AdminSessionStoreClient != nil {
			if err := AdminSessionStoreClient.Close(); err != nil {
				errs = append(errs, err)
			}
		}
		return errors.Join(errs...)
	})

	Log.Debug("redis enabled, init success")

	return nil
}

func initCache() error {
	if !config.Current().Data.Cache.Enabled {
		Log.Debug("cache disabled, skip")
		return nil
	}

	// 获得不同驱动的存储
	var stored store.StoreInterface
	switch config.Current().Data.Cache.Engine {
	case "redis":
		cnf := config.Current().Data.Cache.Redis
		if len(cnf.Addr) == 0 || !strings.Contains(cnf.Addr, ":") {
			return xerror.New("cache redis config not exist")
		}

		_cacheRedisClient = redis.NewClient(&redis.Options{
			Addr:     cnf.Addr,
			Password: cnf.Password,
			DB:       cnf.DB,
		})
		// redis span 追踪 hook（trace 延后清理：cache client 与主库同待遇；
		// Trace 未启用或 RedisSpan 关闭时 RedisHook 返回 nil——判空防 AddHook(nil) panic）
		if h := telemetry.RedisHook(); h != nil {
			_cacheRedisClient.AddHook(h)
		}
		if err := _cacheRedisClient.Ping(context.Background()).Err(); nil != err {
			return xerror.Wrap(err, "cache redis connect failed")
		}

		stored = redisstore.NewRedis(
			_cacheRedisClient,
			store.WithExpiration(15*time.Minute), // 默认缓存15分钟，防止缓存默认永存
		)
	default:
		return xerror.New("cache engine not supported (set [data.cache].engine, currently redis)")
	}

	cacheManager := cache.New[string](stored)
	_cacheManager = cacheManager
	RegisterRelease(func(ctx context.Context) error {
		if _cacheRedisClient != nil {
			return _cacheRedisClient.Close()
		}
		return nil
	})
	Log.Debug("cache manger init ... success")
	return nil
}

func initLocker() error {
	if !config.Current().Data.Locker.Enabled {
		Log.Debug("locker disabled, skip")
		return nil
	}

	var (
		err    error
		lock   locker.ILocker
		client *redis.Client
	)
	switch config.Current().Data.Locker.Engine {
	case "redis":
		cnf := config.Current().Data.Locker.Redis
		lock, client, err = inlocker.RedisLocker(&redis.Options{
			Addr:     cnf.Addr,
			Password: cnf.Password,
			DB:       cnf.DB,
		})
	default:
		return xerror.New("locker engine not supported (set [data.locker].engine, currently redis)")
	}
	if nil != err {
		return err
	}

	// redis span 追踪 hook（trace 延后清理：locker client 同主库待遇；
	// 构造后挂载——锁操作晚于启动期，无竞态；判空防 AddHook(nil) panic）
	if client != nil {
		if h := telemetry.RedisHook(); h != nil {
			client.AddHook(h)
		}
	}

	_locker = lock
	RegisterRelease(func(ctx context.Context) error {
		var errs []error
		if lock != nil {
			if err := lock.Close(); err != nil {
				errs = append(errs, err)
			}
			if err := lock.Wait(); err != nil {
				errs = append(errs, err)
			}
		}
		if client != nil {
			if err := client.Close(); err != nil {
				errs = append(errs, err)
			}
		}
		return errors.Join(errs...)
	})
	Log.Debug("locker enabled, init success")

	return nil
}

func MigrateData() error {
	// 分布式迁移所有权：各模块/平台 store 经 registry 登记自己的 AutoMigrate
	if !config.Current().Data.Persistent.Enabled || !config.Current().Data.Persistent.AutoMigrate {
		Log.Debug("database auto migrate disabled, skip")
		return nil
	}

	ctx := context.Background()
	for _, fn := range registry.Migrations() {
		if err := fn(ctx); err != nil {
			return xerror.Wrap(err, "migrate failed")
		}
	}

	return nil
}

func isSQLiteDriver(driver string) bool {
	d := strings.ToLower(strings.TrimSpace(driver))
	return d == "sqlite" || d == "sqlite3"
}
