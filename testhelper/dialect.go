package testhelper

import (
	"os"
	"strings"

	"server-api/internal/config"
)

// DialectEnabled 判定某数据库方言的专属用例是否可跑：以测试配置声明的持久化
// 驱动为准（路径走 ConfigPathOrExample：TEST_CONFIG_PATH → 项目根 storage/
// config/config.toml 等候选，查找落空回退 config.example.toml——与 setup 实际
// 加载的那份配置一致）。postgres 额外认 PG_TEST_DSN——显式给出连接串即视为
// 开启，不要求配置里已声明 postgres 连接，且该判定先于配置加载：CI fresh
// clone、本地尚无 config.toml 等配置不可用形态下，环境串注入的 PG 套件仍
// 开门（配置加载失败不得把显式注入静默 skip 成绿灯）。取串次序与 setup 的
// PostgreSQL 档切换一致：环境串优先于配置声明串；setup 另要求存在 platform
// 连接，本函数无此要求。
func DialectEnabled(driver string) (bool, error) {
	if isPostgresDriver(driver) && testPostgresDSN() != "" {
		return true, nil
	}
	cfg, err := loadTestConfig()
	if err != nil {
		return false, err
	}
	if cfg.HasDriver(driver) {
		return true, nil
	}
	return false, nil
}

// TestDSN 返回指定方言的测试连接串：postgres 优先取 PG_TEST_DSN（环境串优先
// 于配置声明串），否则回退配置声明里该驱动的首个连接串；方言未声明或配置
// 不可读时返回空串。开启判定请走 DialectEnabled/SkipUnlessDialect。
func TestDSN(driver string) string {
	driver = strings.TrimSpace(driver)
	if isPostgresDriver(driver) {
		if dsn := testPostgresDSN(); dsn != "" {
			return dsn
		}
	}
	cfg, err := loadTestConfig()
	if err != nil {
		return ""
	}
	for _, conn := range cfg.Data.Persistent.Connects {
		// 与 config.HasDriver 的归一化口径一致：配置里的 type 是人工维护值，
		// 未填 type 的连接不属于任何方言
		if d := strings.TrimSpace(conn.Driver); d != "" && strings.EqualFold(d, driver) {
			return conn.Dsn
		}
	}
	return ""
}

// SkipUnlessDialect 方言专属用例的门前惯用形态：方言未开启（含测试配置不可读）
// 时跳过当前用例。t 沿用包内 testingT 最小接口（testing.T 自然满足）。
func SkipUnlessDialect(t testingT, driver string) {
	enabled, err := DialectEnabled(driver)
	if err != nil {
		t.Skipf("skip %s-specific cases: test config unavailable: %v", driver, err)
		return
	}
	if !enabled {
		hint := "not declared by test config"
		if isPostgresDriver(driver) {
			hint += " (set PG_TEST_DSN to enable)"
		}
		t.Skipf("skip %s-specific cases: %s", driver, hint)
	}
}

// isPostgresDriver postgres 的识别口径（大小写不敏感，两侧去空白）。
func isPostgresDriver(driver string) bool {
	return strings.EqualFold(strings.TrimSpace(driver), "postgres")
}

// testPostgresDSN 读取 PG_TEST_DSN（去首尾空白，空串按未给处理）。
func testPostgresDSN() string {
	return strings.TrimSpace(os.Getenv("PG_TEST_DSN"))
}

// loadTestConfig 以测试档位加载当前测试配置（不落全局）：方言判定是纯查询，
// config.Load 无全局副作用；加载结果不缓存——单包内重复调用以重复解析换取
// 无状态（配置文件小，解析成本可忽略）。路径经 ConfigPathOrExample：查找
// 落空回退 example 模板，与 setup 的自动发现共用同一回退语义——fresh
// clone（尚无 config.toml）不再因路径缺失而误报配置不可用。
func loadTestConfig() (*config.ProjectConfig, error) {
	path, err := ConfigPathOrExample()
	if err != nil {
		return nil, err
	}
	loaded, err := config.Load([]string{path}, config.LoadOptions{
		StartupEnv:    config.ResolveStartupEnv("test", "", ""),
		DisableDotenv: true,
	})
	if err != nil {
		return nil, err
	}
	return loaded.Config, nil
}
