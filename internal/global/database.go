package global

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/eko/gocache/lib/v4/cache"
	"github.com/eko/gocache/lib/v4/store"
	redisstore "github.com/eko/gocache/store/redis/v4"
	"github.com/gomooth/framework/dbmanager"
	"github.com/gomooth/framework/dbutil"
	"github.com/gomooth/framework/redismanager"
	"github.com/gomooth/locker"
	"github.com/gomooth/xerror"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"server-api/internal/config"
	"server-api/internal/database"
	inlocker "server-api/internal/global/internal/locker"
	"server-api/internal/registry"
	"server-api/internal/telemetry"
)

// Redis 连接名常量：initRedis/initCache 装配时注册进连接管理器的内置连接
// （模块具名连接经 [[data.redis.connects]] 按自声明名注册）。
const (
	// RedisDefault 主 Redis 连接（[data.redis] 单连接键）
	RedisDefault = "default"
	// RedisSessionUser 用户端会话连接——DB 隔离键空间（缺省 DB10）
	RedisSessionUser = "session:user"
	// RedisSessionAdmin 管理端会话连接——DB 隔离键空间（缺省 DB11），
	// 同一用户两端登录互不顶号、Clean 不连坐
	RedisSessionAdmin = "session:admin"
	// RedisCache 缓存存储连接（[data.cache.redis]——缓存键空间/tag 键所在库，
	// 与主 Redis 可分库）
	RedisCache = "cache"
)

var (
	_locker       locker.ILocker
	_cacheManager *cache.Cache[string]

	// _redisManager Redis 连接管理器（进程内单例，恒非 nil）：Redis 相关
	// 连接统一按名注册/取用
	_redisManager = redismanager.NewMemoryManager()

	// _redisManagerReleaseRegistered 管理器回收钩子已登记标志（同批装配
	// 只登记一次；随 ResetForTest 复位供测试复跑重登记）
	_redisManagerReleaseRegistered bool
)

func Database() dbmanager.IDatabaseManager {
	return database.Database()
}

// Redis Redis 连接管理器（恒非 nil）：initRedis/initCache 把各 Redis 连接
// （主连接、两端会话、[[data.redis.connects]] 具名连接、缓存存储连接）
// 注册进同一管理器，消费方按名取用——
//
//	client, err := global.Redis().Get(global.RedisDefault)
//
// redis 未启用时全部连接不装配，Get 返回 not found（fail-fast，等价旧
// 访问器的 disabled 报错语义）。
func Redis() redismanager.IRedisManager {
	return _redisManager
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
	cfg := config.Current().Data.Redis
	if !cfg.Enabled {
		Log.Debug("redis disabled, skip")
		return nil
	}

	// 连接名冲突先行校验（不触网）：manager.Register 对重名是
	// last-write-wins（不报错），静默顶替会掩盖配置笔误——内置名
	// （default/session:user/session:admin/cache）保留，connects 彼此及与
	// 内置名重名即启动报错。cache 尤须挡下：同名 connects 放行会被 initCache
	// 的注册静默顶替，模块经 redis_connect = "cache" 拿到的是缓存存储
	// client（addr/db 皆错的误路由）。全部校验先于任何连接构造，配置错误
	// 不等探活超时才暴露
	used := map[string]struct{}{
		RedisDefault:      {},
		RedisSessionUser:  {},
		RedisSessionAdmin: {},
		RedisCache:        {},
	}
	for i := range cfg.Connects {
		name := cfg.Connects[i].Name
		if name == "" {
			return xerror.New("redis connect name required (set [[data.redis.connects]].name)")
		}
		if _, dup := used[name]; dup {
			return xerror.New("redis connect name duplicated: " + name)
		}
		used[name] = struct{}{}
	}

	// redis span 追踪 hook：各 client 构造后统一挂载。Trace 未启用或
	// RedisSpan 关闭时 RedisHook 返回 nil——AddHook(nil) 会 panic，判空必须
	redisHook := telemetry.RedisHook()

	// register 装配一只已探活的连接：Ping 成功才入管理器（探活失败即整体
	// 失败，不留半只死连接）
	register := func(name string, client *redis.Client) error {
		if redisHook != nil {
			client.AddHook(redisHook)
		}
		if err := client.Ping(context.Background()).Err(); nil != err {
			return xerror.Wrap(err, "redis client connect failed: "+name)
		}
		return Redis().Register(name, client)
	}

	if err := register(RedisDefault, redis.NewClient(&redis.Options{
		Addr:     cfg.Addr,
		Password: cfg.Password,
		DB:       cfg.DB,
	})); err != nil {
		return err
	}

	// 用户端/管理端会话客户端：DB 隔离实现端口间键空间隔离（缺省 user=10、admin=11）
	if err := register(RedisSessionUser, redis.NewClient(&redis.Options{
		Addr:     cfg.Addr,
		Password: cfg.Password,
		DB:       config.Current().UserSessionRedisDB(),
	})); err != nil {
		return err
	}
	if err := register(RedisSessionAdmin, redis.NewClient(&redis.Options{
		Addr:     cfg.Addr,
		Password: cfg.Password,
		DB:       config.Current().AdminSessionRedisDB(),
	})); err != nil {
		return err
	}

	// 具名连接：模块经 [modules.<name>].redis_connect 按名取用
	// （缺省 default 即上方主连接）
	for i := range cfg.Connects {
		cn := cfg.Connects[i]
		if err := register(cn.Name, redis.NewClient(&redis.Options{
			Addr:     cn.Addr,
			Password: cn.Password,
			DB:       cn.DB,
		})); err != nil {
			return err
		}
	}

	registerRedisCloseAll()

	Log.Debug("redis enabled, init success")

	return nil
}

// registerRedisCloseAll 登记连接管理器统一回收：redis 与缓存两条装配路径
// 共用一条回收钩子（幂等——同批装配只登记一次；CloseAll 关连接并清表，
// 此后 Get 报 not found）。随 ResetForTest 复位，测试复跑可重登记。
func registerRedisCloseAll() {
	if _redisManagerReleaseRegistered {
		return
	}
	_redisManagerReleaseRegistered = true
	RegisterRelease(func(ctx context.Context) error {
		return Redis().CloseAll()
	})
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

		cacheClient := redis.NewClient(&redis.Options{
			Addr:     cnf.Addr,
			Password: cnf.Password,
			DB:       cnf.DB,
		})
		// redis span 追踪 hook（trace 延后清理：cache client 与主库同待遇；
		// Trace 未启用或 RedisSpan 关闭时 RedisHook 返回 nil——判空防 AddHook(nil) panic）
		if h := telemetry.RedisHook(); h != nil {
			cacheClient.AddHook(h)
		}
		if err := cacheClient.Ping(context.Background()).Err(); nil != err {
			return xerror.Wrap(err, "cache redis connect failed")
		}
		if err := Redis().Register(RedisCache, cacheClient); nil != err {
			return err
		}

		stored = redisstore.NewRedis(
			cacheClient,
			store.WithExpiration(15*time.Minute), // 默认缓存15分钟，防止缓存默认永存
		)
	default:
		return xerror.New("cache engine not supported (set [data.cache].engine, currently redis)")
	}

	cacheManager := cache.New[string](stored)
	_cacheManager = cacheManager
	// 缓存连接的回收统一走管理器 CloseAll：随 initRedis 已登记时此处为
	// no-op；仅缓存启用形态（redis 关闭）由此处补登记
	registerRedisCloseAll()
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

// MigrateData 执行启动期迁移（auto_migrate 门控）：先跑具名版本化迁移
// （forward-only：仅在未应用过时执行一次，经 Migrator 留痕 schema_migrations，
// 数据库级锁串行化同时启动的进程），再跑无名基线闭包（每次启动都执行的幂等
// AutoMigrate——同在这把数据库级锁下执行）。
//
// 具名迁移在其目标连接上执行：连接名由 Migration.DBConnect 在此求值（执行期，
// 配置解析之后）；应用记录恒写 platform。目标连接与 platform 不同库、或目标
// 为 MySQL（DDL 隐式提交）的迁移，其记录与执行不能同事务——Up 在目标库先行
// 提交，应用记录随后提交（失败语义见 Migrator.Run）。
//
// 迁移产生 DDL；PostgreSQL 下同库其他运行中实例的已缓存语句会失配（SQLSTATE
// 0A000）直到重启——见 docs/deployment.md「数据库方言」。
func MigrateData() error {
	// 分布式迁移所有权：各模块/平台 store 经 registry 登记自己的 AutoMigrate
	if !config.Current().Data.Persistent.Enabled || !config.Current().Data.Persistent.AutoMigrate {
		Log.Debug("database auto migrate disabled, skip")
		return nil
	}

	ctx := context.Background()

	if versioned := registry.MigrationsVersioned(); len(versioned) > 0 {
		if err := migrateVersioned(ctx, versioned); err != nil {
			return xerror.Wrap(err, "migrate failed")
		}
	}

	if baselines := registry.Migrations(); len(baselines) > 0 {
		if err := migrateBaselines(ctx, baselines); err != nil {
			return xerror.Wrap(err, "migrate failed")
		}
	}

	return nil
}

// baselineLocker 无名基线闭包的互斥执行口——生产实现是 *database.Migrator 的
// WithLock（与具名迁移同一把咨询锁）；收窄为接口只为测试能注入记录调用的替身。
type baselineLocker interface {
	WithLock(ctx context.Context, fn func() error) error
}

// newBaselineLocker 无名基线闭包加锁执行器的构造点（记录库恒为 platform）；
// 包级变量是测试注入位。
var newBaselineLocker = func(recordDB *gorm.DB) baselineLocker {
	return database.NewMigrator(recordDB, Log)
}

// migrateBaselines 在迁移咨询锁下按登记顺序执行无名基线闭包：与具名迁移同一
// 把锁、同一记录库 platform——api 与 worker 同时首启时，后到者等先到者的基线
// AutoMigrate 做完再进入（否则两个进程可能在同一条 CREATE TABLE 上竞争）。
// 闭包本体在各模块自己的连接上执行：锁只负责串行化，不给闭包传连接。
func migrateBaselines(ctx context.Context, baselines []func(ctx context.Context) error) error {
	recordDB, err := Database().Get("platform")
	if err != nil {
		return xerror.Wrap(err, "get record db failed")
	}
	return newBaselineLocker(recordDB).WithLock(ctx, func() error {
		for _, fn := range baselines {
			if err := fn(ctx); err != nil {
				return err
			}
		}
		return nil
	})
}

// versionedMigrator 具名迁移的执行口——生产实现是 *database.Migrator；收窄为接口
// 只为测试能注入记录调用的替身。
type versionedMigrator interface {
	Run(ctx context.Context, target *gorm.DB, migrations []registry.Migration) ([]string, error)
}

// newVersionedMigrator 具名迁移执行器的构造点（记录库恒为 platform）；包级变量
// 是测试注入位。
var newVersionedMigrator = func(recordDB *gorm.DB) versionedMigrator {
	return database.NewMigrator(recordDB, Log)
}

// migrationGroup 同一目标连接上的一组具名迁移（组内保持登记顺序）。
type migrationGroup struct {
	target     *gorm.DB
	migrations []registry.Migration
}

// migrateVersioned 按目标连接分组执行具名迁移：连接名由 Migration.DBConnect 在
// 执行期求值（nil = platform；登记先于配置解析，故登记项只登记函数、不提前
// 求值），应用记录恒写 platform 连接。全部连接名先于任何迁移执行解析——取不到
// （配置笔误）即明确报错，不留下部分应用的库。
//
// 每个目标连接一轮 Run（PostgreSQL 上即一轮咨询锁加解锁），而不是逐条迁移各
// 加解锁一轮：组内保持登记顺序，组间按该连接首次出现的顺序执行——不同连接上
// 的迁移之间不再保证登记顺序（各连接的迁移只操作各自库内的对象）。
func migrateVersioned(ctx context.Context, migrations []registry.Migration) error {
	recordDB, err := Database().Get("platform")
	if err != nil {
		return xerror.Wrap(err, "get record db failed")
	}

	groups, err := resolveMigrationGroups(migrations)
	if err != nil {
		return err
	}

	migrator := newVersionedMigrator(recordDB)
	for _, group := range groups {
		if _, err := migrator.Run(ctx, group.target, group.migrations); err != nil {
			return err
		}
	}
	return nil
}

// resolveMigrationGroups 解析各迁移的目标连接（全部解析成功后才返回——任一
// 连接取不到即报错）并按目标连接（连接句柄）分组：组间按连接首次出现的顺序，
// 组内保持登记顺序。
func resolveMigrationGroups(migrations []registry.Migration) ([]migrationGroup, error) {
	targets := make([]*gorm.DB, len(migrations))
	for i, mig := range migrations {
		name := "platform"
		if mig.DBConnect != nil {
			name = mig.DBConnect()
		}
		target, err := Database().Get(name)
		if err != nil {
			return nil, fmt.Errorf("migration %s db connect %q unavailable: %w", mig.Name, name, err)
		}
		targets[i] = target
	}

	var groups []migrationGroup
	byTarget := make(map[*gorm.DB]int)
	for i, mig := range migrations {
		if at, ok := byTarget[targets[i]]; ok {
			groups[at].migrations = append(groups[at].migrations, mig)
			continue
		}
		byTarget[targets[i]] = len(groups)
		groups = append(groups, migrationGroup{target: targets[i], migrations: []registry.Migration{mig}})
	}
	return groups, nil
}

func isSQLiteDriver(driver string) bool {
	d := strings.ToLower(strings.TrimSpace(driver))
	return d == "sqlite" || d == "sqlite3"
}
