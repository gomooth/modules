# framework/dbcache

数据库查询结果缓存：`First`/`List`/`Paginate`/`Remember` 未命中经 query 回调回源，命中直接返回；Tag 失效（`Clear` + `ClearWith*`）做按维度精确失效，`dbquery.IQuery` 直接作缓存键维度。开发约定见 `.claude/rules/repository-cache-standard.md`。

## 何时用 / 何时不用

「查库结果可缓存、写操作要按 ID/tag/key 精确失效」的场景用。通用对象缓存用 `framework/cache`（边界：dbcache 面向查询域，带 Tag 失效与编解码；cache 是裸键值面）。事务内一致性读不经本包——query 回调走 searcher 原始 DB 连接、不参与事务，需要时直接 `ISearcher.WithTx(tx)` 读库。

## 陷阱

- query 回调不参与事务：缓存未命中回源用的是原始连接。
- 更换编解码器（`WithCodec`，默认 `JSONCodec`，可换 `MsgpackCodec`/`GobCodec`）会使现有缓存数据全部失效。
- `WithTagSweeper` 的扫删闭包须按双模式收窄键族：实例名互为前缀时（如 `foo` 与 `foo2`），宽前缀会连带兄弟实例键族。
- `ClearWithAll(true)` 语义是清空本实例；通用 tag `dbcache` 为跨实例共享键，任何实现都不应点名它。
- 错误默认不缓存；`WithErrorCacheTTL`（推荐 30s）开启错误占位防错误风暴。

## 最小示例

```go
dbc := dbcache.New[User, UserFilter]("user", strCacheMgr,
    dbcache.WithExpiration(5*time.Minute),
    dbcache.WithErrorCacheTTL(30*time.Second),
)
users, total, err := dbc.Paginate(ctx, q, func(ctx context.Context) ([]*User, uint, error) {
    return searcher.Paginate(ctx, q) // 未命中回源
})
_ = dbc.Clear(ctx, dbcache.ClearWithID(id), dbcache.ClearWithTags("user"))
```

## 签名
`go doc -all github.com/gomooth/framework/dbcache`
