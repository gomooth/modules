# framework/cache/memstore
> 使用方零引用，用前评估收益。

jellydator/ttlcache 客户端到 gocache store 的适配器：`NewTTLCache` 产出 `store.StoreInterface` 供 gocache 使用；`ItemCount` 产出条目计数闭包，配 `cache.WithItemCountFunc` 做容量上限。

## 何时用 / 何时不用

把进程内 TTL 缓存接为 `framework/cache` 的底层 store 时用；仅两个入口，能力面即 TTL 过期与条目计数。Redis 等分布式缓存不经本包——自行实现 gocache store 适配器。

## 陷阱

暂无记录。

## 最小示例

```go
// client 为 *ttlcache.Cache[string, any]，由调用方创建并启动过期清理
storeIface := memstore.NewTTLCache(client)
countFn := memstore.ItemCount(client) // 传入 cache.WithItemCountFunc(countFn)
```

## 签名
`go doc -all github.com/gomooth/framework/cache/memstore`
