package testhelper

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/gomooth/xerror"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/secrets"
)

// SetupOptions 定义测试初始化的选项
type SetupOptions struct {
	// ConfigPath 指定配置文件路径，如果为空则自动发现。
	// 相对路径的解析锚是项目根（chdir 发生在本字段使用之前）
	ConfigPath string

	// WithDB 是否初始化数据库连接
	WithDB bool

	// WithRedis 是否初始化Redis连接
	WithRedis bool

	// WithCache 是否初始化缓存
	WithCache bool

	// WithLocker 是否初始化分布式锁
	WithLocker bool

	// LogLevel 测试日志级别，默认 "debug"
	LogLevel string

	// Env 测试环境标识（缺省 "test"）：解析配置前作为启动期环境标识传入
	// （旗标级），决定 config.<env>.toml 覆盖层的发现档位并写入最终配置的
	// [app].env；留空则跟随配置文件的 [app].env 推导（同真实进程的未提供形态）
	Env string
}

// DefaultSetupOptions 返回默认的测试初始化选项
func DefaultSetupOptions() SetupOptions {
	return SetupOptions{
		WithDB:     false, // 单元测试默认不连接数据库
		WithRedis:  false,
		WithCache:  false,
		WithLocker: false,
		LogLevel:   "debug",
		Env:        "test",
	}
}

// SetupTest 使用默认选项初始化测试环境
// 自动发现配置文件并初始化全局配置和日志
func SetupTest() error {
	return SetupTestWithOptions(DefaultSetupOptions())
}

// SetupTestWithDB 初始化测试环境并包含数据库支持
// 适用于需要数据库访问的集成测试
func SetupTestWithDB() error {
	opts := DefaultSetupOptions()
	opts.WithDB = true
	opts.WithRedis = true
	opts.WithCache = true
	opts.WithLocker = true
	return SetupTestWithOptions(opts)
}

// SetupTestWithOptions 使用自定义选项初始化测试环境
func SetupTestWithOptions(opts SetupOptions) error {
	// -short 单测档短路（CI 门禁约定）：TestMain 阶段 flag
	// 未解析、testing.Short() 恒 false——先幂等解析再判。命中即走 RunMain
	// 既有「setup 失败 → 可见 skip + 绿」通道（bootstrap 手写口同理）。
	if !flag.Parsed() {
		flag.Parse()
	}
	if testing.Short() && (opts.WithDB || opts.WithRedis || opts.WithCache || opts.WithLocker) {
		return fmt.Errorf("heavy tier skipped in short mode (go test -short)")
	}

	// 0. CWD 锚定：切到项目根，所有相对路径（共享包 storageRoot、框架
	// logger 默认路径、重解析后的相对 log.dir）统一解析到根——游离
	// storage 目录的根源即 CWD 相对路径落在测试包目录。必须在 findConfigFile 之前：goModConfigFinder 依赖
	// os.Getwd 向上找 go.mod。幂等：重复 setup chdir 同一路径无副作用。
	if root, err := FindProjectRoot(); err != nil {
		return err
	} else if err := os.Chdir(root); err != nil {
		return err
	}

	// 1. 查找配置文件
	configPath := opts.ConfigPath
	if configPath == "" {
		var err error
		configPath, err = ConfigPathOrExample()
		if err != nil {
			return err
		}
	}

	// 2. 加载配置：测试环境标识在解析前作为启动期环境标识传入（旗标级），
	// config.<env>.toml 覆盖层随测试档位被发现；最终配置的 [app].env 即该值。
	// 禁用 .env：主文件同目录的 .env 是开发者本机的起步文件，不得泄进测试
	// （变量取值与 <前缀>_APP_ENV 的档位翻转都不例外）——测试只认显式给定的输入
	if _, err := global.LoadConfig([]string{configPath}, config.LoadOptions{
		StartupEnv:    config.ResolveStartupEnv(opts.Env, "", ""),
		DisableDotenv: true,
	}); err != nil {
		return err
	}

	// 2.1 凭证加密密钥（与启动期同款：bootstrap.initialize 在解析配置后注入）：
	// 配置了 [app].encryption_key 时直接使用；未配置时注入测试缺省密钥——测试
	// 进程按「已配置」启动（与入库配置带测试密钥时的行为一致），凭证相关功能
	// 在测试里开箱可用。依赖「未配置」的用例用 secrets.ResetForTest() 显式复位。
	key := global.Config().App.EncryptionKey
	if key == "" {
		key = testEncryptionKey
		global.Config().App.EncryptionKey = key
	}
	if err := secrets.Init(key); err != nil {
		return err
	}

	// JWT 签发密钥同理：配置未给 [app].secret 时注入测试缺省值——登录签发
	// 链需要非空密钥，零配置形态（CI 锚定样例配置、密钥键为变量引用且无
	// 环境来源时展开为空）下补位；已配置（开发者本地 config.toml）保持原值。
	cfg := global.Config()
	if cfg.App.Secret == "" {
		cfg.App.Secret = testJWTSecret
	}

	// 2.5 基础设施差异程序化置位（配置已载入、数据库未初始化）：启用档位随
	// SetupOptions 选项写入，Redis 地址与 PostgreSQL 连接随环境变量改写。
	if err := applyInfraOverrides(opts); err != nil {
		return err
	}

	// 3. 设置测试日志级别
	if opts.LogLevel != "" {
		global.Config().App.Log.Level = opts.LogLevel
	}

	// 4. 修复配置中的相对路径，使其相对于项目根目录
	if err := fixRelativePaths(); err != nil {
		return err
	}

	// 5. 初始化日志，使用固定的 "test" 作为日志目录
	if err := global.InitLogger("test"); err != nil {
		return err
	}

	// 6. 初始化数据库（如果请求）。连接名齐备即幂等跳过：进程内已初始化
	// （TestMain 一档 + 用例级再调、或 -count 复跑迭代）时配置的连接
	// 已全部在注册表；真重名装配错误只在首装（表未齐）时发生、照常报错
	// ——区分「已初始化幂等」与「配置重名」，不吞真实装配错误
	if opts.WithDB && persistentConnsMissing() {
		// 进程级隔离（首装时一次）：派生本进程独占库与 Redis db——跨包
		// 并行测试对共享库/缓存键的互删与内容互串结构性消除
		if err := isolateTestProcess(); err != nil {
			return err
		}
		if err := global.InitDataBase(); err != nil {
			return err
		}
	}

	return nil
}

// applyInfraOverrides 把基础设施差异程序化置位进已载入的内存态配置（配置
// 载入之后、数据库初始化之前调用）：启用档位随 SetupOptions 选项写入，
// Redis 地址与 PostgreSQL 连接随环境变量改写——测试进程不再依赖入库配置
// 文件预先写好这些差异。全部输入缺席时不做任何改写。
func applyInfraOverrides(opts SetupOptions) error {
	// -short 单测档不做置位：轻档 setup 在该档照常执行，基础设施差异改写
	// 只属于需要真实设施的完整档
	if testing.Short() {
		return nil
	}
	cfg := global.Config()

	if opts.WithRedis {
		cfg.Data.Redis.Enabled = true
	}
	if opts.WithCache {
		cfg.Data.Cache.Enabled = true
	}
	if opts.WithLocker {
		cfg.Data.Locker.Enabled = true
	}

	if addr := strings.TrimSpace(os.Getenv("TEST_REDIS_ADDR")); addr != "" {
		cfg.Data.Redis.Addr = addr
		// 具名连接（[[data.redis.connects]]）随主连接同源改写：initRedis
		// 对每只注册连接逐只探活，漏改写即在异址环境启动失败
		for i := range cfg.Data.Redis.Connects {
			cfg.Data.Redis.Connects[i].Addr = addr
		}
		cfg.Data.Cache.Redis.Addr = addr
		cfg.Data.Locker.Redis.Addr = addr
		cfg.Consumer.Redis.Addr = addr
		cfg.Producer.Redis.Addr = addr
	}

	if dsn := strings.TrimSpace(os.Getenv("PG_TEST_DSN")); dsn != "" {
		found := false
		for i := range cfg.Data.Persistent.Connects {
			conn := &cfg.Data.Persistent.Connects[i]
			if conn.Name == "platform" {
				conn.Driver = "postgres"
				conn.Dsn = dsn
				found = true
				break
			}
		}
		if !found {
			return xerror.New("PG_TEST_DSN 已设置但配置里没有名为 platform 的数据库连接——PostgreSQL 档无法切换")
		}
	}

	return nil
}

// testEncryptionKey 测试进程的缺省凭证加密密钥（32 字节随机数的 base64）：
// 配置未提供 [app].encryption_key 时由 SetupTestWithOptions 注入 secrets 并
// 写回配置——测试进程按「已配置」启动（与入库配置带测试密钥时的行为一致）。
// 依赖「未配置」语义的用例用 secrets.ResetForTest() 显式复位。
const testEncryptionKey = "l6dW/tB1sZt9mMQHZOelX9FyxqMJwG82s2aFKUkdIjU="

// testJWTSecret 测试进程的缺省 JWT 签发密钥：配置未给 [app].secret 时注入。
// 样例配置的密钥键为变量引用形态，CI 无环境来源时展开为空，而登录签发链
// 需要非空密钥。取值固定公开（测试基建值、非生产秘密），与样例出厂密钥
// （config.DefaultExampleSecret）不同值。
const testJWTSecret = "ci-test-secret-not-for-production"

// ConfigPathOrExample 返回可用的测试配置路径：优先本地 config.toml
// （git-ignored 开发者态），fresh clone（尚无 config.toml）锚定 example
// 模板（sqlite 开箱配置，CWD 无关）——而非静默跳过整包 DB 用例（误导性
// 绿灯）。setup 的自动发现与用例级显式取路径（bootstrap command_test）
// 共用此回退语义。
func ConfigPathOrExample() (string, error) {
	path, err := findConfigFile()
	if err == nil {
		return path, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	root, rerr := FindProjectRoot()
	if rerr != nil {
		return "", err
	}
	example := filepath.Join(root, "storage", "config", "config.example.toml")
	if _, serr := os.Stat(example); serr != nil {
		return "", err
	}
	return example, nil
}

// FindProjectRoot 通过定位go.mod文件查找项目根目录
func FindProjectRoot() (string, error) {
	// 从当前目录开始
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}

	// 向上遍历目录树查找go.mod
	for {
		goModPath := filepath.Join(dir, "go.mod")
		if _, err := os.Stat(goModPath); err == nil {
			return dir, nil
		}

		// 移动到父目录
		parent := filepath.Dir(dir)
		if parent == dir {
			// 到达根目录
			break
		}
		dir = parent
	}

	return "", errors.New("go.mod not found (not a Go module?)")
}

// findProjectRoot 是FindProjectRoot的内部版本
func findProjectRoot() (string, error) {
	return FindProjectRoot()
}

// fixRelativePaths 确保配置中的所有相对路径都是相对于项目根目录的绝对路径
func fixRelativePaths() error {
	projectRoot, err := findProjectRoot()
	if err != nil {
		return err
	}

	// 修复日志目录
	if !filepath.IsAbs(global.Config().App.Log.Dir) {
		global.Config().App.Log.Dir = filepath.Join(projectRoot, global.Config().App.Log.Dir)
		// 确保目录存在
		if err := os.MkdirAll(global.Config().App.Log.Dir, 0755); err != nil {
			return fmt.Errorf("failed to create log directory %s: %w", global.Config().App.Log.Dir, err)
		}
	}

	// 修复静态资源路径（如果存在）
	if global.Config().Server.Resource.Path != "" && !filepath.IsAbs(global.Config().Server.Resource.Path) {
		global.Config().Server.Resource.Path = filepath.Join(projectRoot, global.Config().Server.Resource.Path)
	}

	// 注意：当前版本的OpenAPI配置没有Resource字段
	// 如果将来需要，在此添加类似的修复

	return nil
}

// findConfigFile 使用默认查找器查找配置文件
func findConfigFile() (string, error) {
	finder := NewDefaultConfigFinder()
	return finder.Find()
}

// Cleanup 在测试后执行清理操作
// 应该在TestMain中的m.Run()之后调用
func Cleanup() {
	// 释放已注册的全局基础设施资源（Redis/Cache/DB/Producer 等），LIFO 顺序。
	// 测试环境记录错误但不影响清理流程。
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := global.Release(ctx); err != nil {
		// 测试环境记录但不影响清理流程
		_ = err
	}
	// 进程隔离收尾（Release 之后——连接已关，独立管理连接 DROP 派生库、
	// 删派生 sqlite 文件）
	cleanupIsolation()
	log.Println("test cleanup completed")
}

// SetupFunc 是 TestMain 统一入口 RunMain 接受的初始化函数形态
// （SetupTest / SetupTestWithDB / SetupTestWithOptions 同签名）。
type SetupFunc func() error

// testingM 是 testing.M 的最小接口，沿用 testingT 先例避免直接依赖 testing。
type testingM interface {
	Run() int
}

// RunMain 收敛测试包 TestMain 八行样板为一行：
//
//	func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }
//
// 语义与既有样板逐条对齐：setup 失败按 skip 语义退出（os.Exit(0)，日志带
// 调用方包名，保留「哪个包 skip 了」的可诊断性）；成功则 m.Run() 后
// Cleanup() 再以测试退出码退出。含额外初始化/自定义清理顺序的包
// （先例：internal/bootstrap 的 command_test.go）不适用，保留手写 TestMain。
func RunMain(m testingM, setup SetupFunc) {
	os.Exit(runMain(m.Run, setup, Cleanup, callerPackage()))
}

// runMain 是 RunMain 的可测内核（不碰 os.Exit，返回进程退出码）：
// runTests/cleanup/pkg 由 RunMain 注入真实实现，单测注入桩实现。
func runMain(runTests func() int, setup SetupFunc, cleanup func(), pkg string) int {
	if err := setup(); err != nil {
		log.Printf("skip %s tests: setup failed: %v", pkg, err)
		return 0
	}
	code := runTests()
	cleanup()
	return code
}

// callerPackage 推导直接调用 RunMain 的测试包导入路径（去掉模块前缀），
// 供 skip 消息定位「哪个包 skip 了」。栈深契约：仅供 RunMain 调用
// （帧0=callerPackage、帧1=RunMain、帧2=调用方 TestMain）。
func callerPackage() string {
	pc, _, _, ok := runtime.Caller(2)
	if !ok {
		return "?"
	}
	fn := runtime.FuncForPC(pc)
	if fn == nil {
		return "?"
	}
	full := fn.Name() // 形如 "server-api/modules/account.TestMain"
	if i := strings.LastIndexByte(full, '.'); i > 0 {
		full = full[:i]
	}
	if prefix := modulePath(); prefix != "" {
		full = strings.TrimPrefix(strings.TrimPrefix(full, prefix), "/")
	}
	return full
}

// modulePath 返回当前测试二进制的模块路径（BuildInfo 随 go test 一同嵌入），
// 用于从函数全名剥掉模块前缀；读取失败返回空串（保留全名，仍可诊断）。
func modulePath() string {
	if bi, ok := debug.ReadBuildInfo(); ok {
		return bi.Main.Path
	}
	return ""
}

// GetTestConfigPath 返回测试中使用的配置文件路径（TEST_CONFIG_PATH → 项目
// config.toml 候选查找，落空回退 config.example.toml）。与 loadTestConfig、
// setup 自动发现共用 ConfigPathOrExample 同一回退语义——fresh clone（尚无
// config.toml）返回 example 路径而非报错。这对于需要知道配置位置的测试很有用。
func GetTestConfigPath() (string, error) {
	return ConfigPathOrExample()
}

// IsCI 检查是否在CI环境中运行
func IsCI() bool {
	return os.Getenv("CI") == "true" ||
		os.Getenv("GITHUB_ACTIONS") == "true" ||
		os.Getenv("GITLAB_CI") == "true"
}

// SkipIfCI 如果在CI环境中运行则跳过测试
// 用于需要本地资源的测试
func SkipIfCI(t testingT) {
	if IsCI() {
		t.Skip("Skipping test in CI environment")
	}
}

// testingT 是testing.T的最小接口，避免直接依赖
type testingT interface {
	Skip(args ...any)
	Skipf(format string, args ...any)
}

// persistentConnsMissing 配置声明的持久化连接是否有未注册者（用于
// setup 的幂等跳过判定：全在注册表 = 进程内已初始化）。
func persistentConnsMissing() bool {
	registered := map[string]bool{}
	for _, name := range global.Database().List() {
		registered[name] = true
	}
	for _, conn := range config.Current().Data.Persistent.Connects {
		if !registered[conn.Name] {
			return true
		}
	}
	return false
}
