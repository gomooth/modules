# locker

分布式锁约定与 Redis 实现：根包 `ILocker`（`Lock`/`TryLock`/`UnLock`/`Close`/`Wait`，实例级 owner 可重入）+ 可选 `FencingTokener`/`Metrics`/`Tracer` 接口；`redislock.New(client, opts...)` 唯一 Redis 实现（看门狗续期、锁丢失回调、Fencing Token）；`lockhelper.Key` 拼键助手；`otel` 适配器接 OpenTelemetry。

## 何时用 / 何时不用

跨进程互斥（模板先例：`failed:replay` 命令互斥——`global.Locker()` 取实例，底层即 `redislock.New`）。平台侧统一经 `global.Locker()` 薄持进程单例，业务模块不自建连接。进程内同步/缓存不是锁——那是 framework/cache 与语言原生件；单实例内防并发用 `sync` 族。

### lockhelper / otel
> 使用方零引用，用前评估收益。

`lockhelper.Key(key, keys...)` 拼锁键（自动过滤空片段，防 `app::biz` 形态键名）；`otel` 的 `NewMetricsProvider(meterProvider, opts...)`/`NewTracerProvider(tracerProvider)` 把 `locker.Metrics`/`locker.Tracer` 接到 OpenTelemetry（`WithStrictMetrics` 严格校验未知指标名，仅测试环境用）。

## 陷阱

- 同一 `ILocker` 实例对同一 key 可重入，且协程间可互相解锁——不同协程独立竞争同一 key 必须各自创建实例（接口文档明示，共享实例时互解锁）。
- `Close()` 不释放 Redis 中的锁（靠 TTL 自然过期）；`Wait()` 必须在 `Close()` 之后调用（典型收尾 `lk.Close(); lk.Wait()`）；Close 前调 Wait 可能提前返回。
- 锁丢失链路：看门狗续期连续失败 → `WithRecoveryProbe`（默认启用）以更长超时做最后一次续期防抖动误报 → 触发 `WithOnLockLost` 回调（独立 goroutine 执行，须线程安全）。
- `WithFencingToken(true)` 每次加锁多一次 Redis INCR；`Token(key)` 返回 0 = 未持有锁/未启用/生成失败；共享资源侧须存最大 token 拒绝旧请求。
- `Lock` 支持重试（`WithRetry` 次数+间隔）与 ctx 取消、Redis 错误也重试；`TryLock` 不重试（占用返回 `ErrLockOccupied`）。
- 解锁不得用已取消的 ctx（模板先例：replay 命令解锁显式 `context.Background()`）。

## 最小示例

```go
lk := redislock.New(rdb,
    redislock.WithTimeout(30*time.Second), // 锁 TTL；看门狗开启后自动续期
    redislock.WithWatchDog(true),
    redislock.WithKeyPrefix("lock:"),      // 缺省 "lock:"
)
if err := lk.Lock(ctx, "failed:replay"); err != nil { ... }
defer func() { _ = lk.UnLock(context.Background(), "failed:replay") }()
// 停机收尾：lk.Close(); lk.Wait()
```

## 签名
`go doc -all github.com/gomooth/locker`
`go doc -all github.com/gomooth/locker/redislock`
`go doc -all github.com/gomooth/locker/lockhelper`
`go doc -all github.com/gomooth/locker/otel`
