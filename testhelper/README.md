# 测试辅助包

`testhelper` 包提供测试初始化的工具函数，解决了重复初始化代码和硬编码配置路径的问题。

## Features

1. **Automatic configuration file discovery** - Searches for `config.toml` in common locations
2. **Unified initialization** - Single function call for all test setup
3. **Flexible options** - Customize initialization with `SetupOptions`
4. **CI awareness** - Detect CI environment and skip tests if needed
5. **Environment variable support** - Use `TEST_CONFIG_PATH` to specify config location

## Usage

### Basic Setup (Unit Tests)

For unit tests that don't need database access:

```go
import "server-api/testhelper"

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTest) }
```

`RunMain` 统一了 TestMain 样板：setup 失败时按 skip 语义退出整包（`os.Exit(0)`，
日志带调用方包名）；成功时 `m.Run()` 后 `Cleanup()` 再退出。

### Setup with Database (Integration Tests)

For integration tests that need database access:

```go
func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }
```

### Custom Setup Options

For advanced configuration:

```go
opts := testhelper.SetupOptions{
    ConfigPath: "/path/to/config.toml", // Optional, auto-discovered if empty
    WithDB:     true,                   // Initialize database
    WithRedis:  true,                   // Initialize Redis
    LogLevel:   "info",                 // Log level
    Env:        "test",                 // Environment
}

if err := testhelper.SetupTestWithOptions(opts); err != nil {
    t.Fatal(err)
}
```

### Skipping Tests in CI

For tests that require local resources:

```go
func TestRequiresLocalDB(t *testing.T) {
    testhelper.SkipIfCI(t) // Skips test in CI environment

    // Test code that needs local database
}
```

### Platform Defect Registry

与本仓测试冲突、但属于模板仓既有且不在本仓修的测试缺陷，经 `PlatformDefects`
登记表逐条登记，CI 环境定向跳过、本地照常跑让缺陷始终可见：

```go
testhelper.SkipPlatformDefect(t, "PD-1") // 用例首行挂跳过；id 未登记直接 panic
```

登记表条目 `PlatformDefect` 三个字段：`ID`（`PD-n` 序号）、`Summary`（缺陷摘要）、
`Ref`（模板侧锚：文档节名 / 模板提交 / 模板 issue，不写仓内自含描述）。三条约束：

1. 只登记模板仓既有、不在本仓修的测试缺陷
2. 方言专属用例的启用差异走 `SkipUnlessDialect` 门控，不走此表
3. 模板修复后删除对应条目与用例首行

## Configuration File Discovery

The package uses a smart, multi-strategy approach to find configuration files:

### Search Strategy (in order):

1. **Environment Variable** (`TEST_CONFIG_PATH`) - Highest priority
   - Explicit path specified by user
   - Useful for CI/CD or custom setups

2. **Project Root Based** (go.mod location) - Most reliable
   - Finds `go.mod` file to determine project root
   - Searches from project root:
     - `storage/config/config.toml`
     - `config/config.toml`
     - `testdata/config.toml`

3. **Relative Path Fallback** - For edge cases
   - Tries common relative paths from test file location
   - Handles deeply nested test files

### Why This Approach is Better:

1. **No Enumeration Problems** - Doesn't rely on hardcoded path lists
2. **Works Anywhere** - Test files can be in any subdirectory
3. **Project-Agnostic** - Works across different project structures
4. **Predictable** - Always finds config relative to project root
5. **Override Support** - Environment variable for special cases

## Environment Variables

- `TEST_CONFIG_PATH`: Override configuration file path
- `TEST_REDIS_ADDR`: Redis address override——testhelper 去首尾空白后写五处 redis 段地址（`[data.redis]`、`[data.cache.redis]`、`[data.locker.redis]`、`[consumer.redis]`、`[producer.redis]`）
- `PG_TEST_DSN`: testhelper 把名为 `platform` 的持久化连接切到 PostgreSQL（驱动置 `postgres`、DSN 换为该值）；配置须含 platform 连接，否则 setup 报错
- `CI`, `GITHUB_ACTIONS`, `GITLAB_CI`: Detect CI environment

两个基础设施变量在配置加载之后、数据库初始化之前消费（`-short` 单测档不触发）；redis/cache/locker 三档启用位随 `SetupOptions` 程序化写入，凭证加密密钥与 JWT 密钥（`[app].secret`）在配置留空时注入固定测试值、非空保持原值。

## Best Practices

1. **Use `TestMain` for package-level setup** - Avoid duplicate `init()` functions
2. **Separate unit and integration tests** - Use `SetupTest()` for unit tests, `SetupTestWithDB()` for integration tests
3. **Skip resource-intensive tests in CI** - Use `SkipIfCI(t)` for tests that need local resources
4. **重档不需要入库配置文件** - 本地重档（或自建重档 CI）用 `TEST_REDIS_ADDR`/`PG_TEST_DSN` 传基础设施差异

## Migration from Old Pattern

**Before:**
```go
func init() {
    // Hardcoded path
    if _, err := global.ParseConfig("../../config/config.toml"); err != nil {
        log.Fatal(err)
    }
    // More initialization...
}
```

**After:**
```go
func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }
```

## File Structure

```
testhelper/
├── setup.go          # 主要测试初始化逻辑（含 RunMain 统一入口）
├── finder.go         # 配置文件查找器接口和实现
├── runmain_test.go   # RunMain 的 skip/正常路径与包名栈推导单测
├── example_test.go   # 使用示例（其 TestMain 为 panic 语义例外，见下）
└── README.md         # 本文档
```

### 模块职责分离

- **setup.go**: 包含测试初始化、选项配置、路径修复、RunMain 统一入口等核心逻辑
- **finder.go**: 专门处理配置文件查找，包含多种查找策略的实现
- **runmain_test.go**: RunMain 的注入式单测（skip 路径 / 正常路径 / 栈深度契约）
- **example_test.go**: 提供使用示例和最佳实践——**例外**：本包自测的 TestMain 是 panic 语义（setup 坏要显式炸、不静默 skip），保留手写形态不走 RunMain

这种分离使得代码更加模块化，便于维护和测试。

## Example

See `example_test.go` for complete usage examples.