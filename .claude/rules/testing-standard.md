---
paths:
  - "/**/*_test.go"
---

# 测试约定

## 测试分档（以纯单测为主）

**纯单测（默认）**：无 TestMain、不读配置、不碰 storage。需要目录用
`t.TempDir()`；碰包级变量（如 `global.BuildParam`）直接改 +
`t.Cleanup`/defer 复位；`global.Config()` 读零值内存态安全（init 预置
零值，无需判空）。import testhelper 仅限工具函数（`FindProjectRoot`/
`IsCI` 等，零 setup 副作用）。范本：`modules/example/example_test.go`。

**轻档 `SetupTest`**：配置 + 日志（不连 DB/Redis）。判据：用例读
`global.Config()` 需要真实配置文件存在、或需要已初始化的日志。用例级
调用或 RunMain 均可。

**重档 `SetupTestWithDB`**：配置 + 日志 + DB/Redis/Cache/Locker。判据：
用例触碰 `global.Database()/Redis()/Cache()/Locker()` 或依赖真实基础设施。

- 集成档（轻/重）统一走 `testhelper/`，避免硬编码路径；自定义场景
  `SetupTestWithOptions()` 按选项初始化
- 初始化时，必须断言 error 为 nil
- 使用标准库 `testing` + `github.com/stretchr/testify` 断言 assert(常规) / require(致命)
- `TestMain` 统一用一行入口，不手写八行样板（setup 失败走 skip 语义、成功跑测后 `Cleanup()`，消息自动带包名）：
  ```go
  func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }
  ```
  含额外初始化/自定义清理顺序的包（先例：`internal/bootstrap/command_test.go`）保留手写形态；testhelper 自测包的 TestMain 为 panic 语义例外（setup 坏要显式炸、不静默 skip，见 `testhelper/example_test.go`）——勿「规范化」成 RunMain

## CWD 锚定

轻/重档 setup 会把进程 CWD 切到项目根（chdir）——所有相对路径（共享包
storageRoot、框架 logger 默认路径）统一解析到根，测试期间不会在包目录
下生成任何 storage 目录。**集成档测试勿依赖「包目录为 CWD」的相对路径
假设**；纯单测不受影响（不切 CWD）。chdir 会影响同进程所有用例：涉及
CWD 的用例**勿开 `t.Parallel`**（或改用 `t.Chdir`，其自带并行禁用语义）。

## 真实 HTTP 可达性验证（响应头/首刷行为）

`httptest.ResponseRecorder` 不冻结头图，**验证不了「客户端实际收到什么」**（如响应头 traceparent 注入）。凡断言响应头可达性、首刷时序的行为，一律走 `httptest.NewServer(handler)` 发真实请求、从 `resp.Header` 断言（先例：`internal/httpserver/trace_integration_test.go` 的 `doRealRequest`）。

## 全局态清理纪律

- 测试内改 `config.Current().App.Trace` 等内存态 + `telemetry.Init()`/`Reset()` 的，必须用 `t.Cleanup(telemetry.Reset)`——**helper 函数内的 `defer Reset()` 会随 helper 返回提前触发**（先例注释见 `trace_context_test.go`）。
- 跨包共享的包级生命周期标志（如 `global` 的 released）泄漏会炸同进程其他包的测试：用例尾部 `t.Cleanup` 复位（先例：`internal/global/release_test.go`）。
- Mock 接口用 `testify/mock`，单元测试避免对 DB/HTTP 真实调用

### 复跑幂等（count=2）

改包级注册态的测试必须复位，保证同进程重复执行（`go test -count=2`）幂等：

- registry 登记（消费者/任务/命令/路由/中间件注册）：`t.Cleanup(registry.ResetForTest)`（先例：`internal/registry/registry_test.go`）
- 全局生命周期标志（released 等）：`t.Cleanup(global.ResetForTest)`
- mqhelper 引擎/生产者表：`t.Cleanup(func() { mqhelper.UnregisterEngineForTest(name) })`、`mqhelper.UnregisterProducerForTest(name)`
- `SetupTestWithDB` 的 DB 初始化自带连接名幂等跳过（进程内已初始化不重复装配，重名仅在首装报错 `database.ErrDuplicateRegistration`）——注册态不在此列，仍需上述钩子自理

### SetupOptions 详解

```go
opts := testhelper.DefaultSetupOptions()
opts.ConfigPath = ""       // 配置文件路径，空则自动发现
opts.WithDB = false        // 是否初始化数据库
opts.WithRedis = false     // 是否初始化 Redis
opts.WithCache = false     // 是否初始化缓存
opts.WithLocker = false    // 是否初始化分布式锁
opts.LogLevel = "debug"    // 日志级别
opts.Env = "test"          // 环境标识
testhelper.SetupTestWithOptions(opts)
```

注意：`WithDB=true` 时会自动设置 `WithRedis=true`、`WithCache=true`、`WithLocker=true`。

## 覆盖要求（每个公开函数）
- **正常路径**：典型合法输入
- **边界条件**：
  - 数值 → 0、±1、min、max、越界(n-1/n/n+1)
  - slice/string/map → nil、空、单元素、满长度/超长
  - 指针 → nil 与有效实例
- **错误路径**：非法入参、返回 error 的场景至少一例

## 辅助工具

```go
// 查找项目根目录
root, err := testhelper.FindProjectRoot()

// 获取测试配置文件路径
path, err := testhelper.GetTestConfigPath()

// CI 环境检测
if testhelper.IsCI() {
// CI 环境逻辑
}
```

## 运行测试

```bash
go test ./...                                      # 全部测试
go test ./testhelper/...                           # testhelper 包测试
go test -run TestFunctionName ./path/to/package    # 指定测试
go test -v ./path/to/package                       # 详细输出
```
