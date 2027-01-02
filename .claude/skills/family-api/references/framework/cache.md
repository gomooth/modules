# framework/cache
> 使用方零引用，用前评估收益。

泛型命名空间缓存（封装 gocache）：`Remember` 回源、自动续期防击穿、容量上限、OTel 指标。底层 store 由 gocache 适配器提供（本族现成件见 `cache/memstore`，Redis 等自行适配）。

## 何时用 / 何时不用

需要「键 → 对象」的通用缓存读写（`Get`/`Set`/`Remember`/`Clear`）且要自动续期、容量限制时用。数据库查询结果缓存不用本包裸搭——`framework/dbcache` 已有 Tag 失效与按查询键缓存（约定见 `.claude/rules/repository-cache-standard.md`）；边界：cache 是裸键值面，dbcache 是查询缓存域。

## 陷阱

- `GetAndDelete` 非原子：并发场景下可能多次读取同一值，勿用于一次性令牌消费。
- `WithMaxItems` 须配合 `WithItemCountFunc` 提供条目计数；超限后仅新 key 的 `Set` 报错，已有 key 更新不受限。
- `NeverExpire`（-1）为永不过期标记；默认过期时间经 `SetDefaultExpire` 全局设置。
- 自动续期默认开启（`WithAutoRenew`），剩余 TTL 低于阈值（默认 20%，`WithRenewThreshold`）时续期。

## 最小示例

```go
ic := cache.New[User]("user", gocacheManager, cache.WithAutoRenew(true))
u, err := ic.Remember(ctx, "base:1", time.Hour, func(ctx context.Context) (*User, error) {
    return loadUser(ctx, 1) // 未命中回源
})
_ = ic.Clear(ctx, "base:1")
```

## 签名
`go doc -all github.com/gomooth/framework/cache`
