---
paths:
  - "/modules/*/internal/cache/*"
---

# DB 缓存层开发规则

- 缓存用 `dbcache.IDBCache[T, F]` + `getCacher()` 模式

## 基本结构

接口命名 `IXxxCache`，结构体仅 `name string` 字段：

```go
type user struct {
    name string
}

func NewUser() IUserCache {
    return &user{name: "user"}
}
```

`name` 即缓存命名空间/键前缀。

## getCacher 辅助方法

缓存实例进程内复用——构造含反射与链路 tracer 分配，不在请求热路径重复；按（`name`，缓存管理器实例）记忆、任一变化才重建（范本 `modules/account/internal/cache/open_app.go` 的 `cacherFor`）：

```go
func (s *user) getCacher() (dbcache.IDBCache[model.VWUser, filter.User], error) {
    cacheManager, err := global.StringCacheManager()
    if err != nil {
        return nil, err
    }
    return cacherFor(s.name, cacheManager), nil
}

// cacherFor 单槽记忆（命名空间 + 缓存管理器实例）；构建同 dbcache.New(s.name, manager, dbcache.WithExpiration(time.Hour))
```

## 穿透查询模式

### 按 ID 查询（标准模式）

回调委托 DAO 查询，缓存命中直接返回：

```go
return cacher.First(ctx, id, func(ctx context.Context) (*model.VWUser, error) {
    return dao.NewVWUser().First(ctx, id)
})
```

### 自定义键（RememberOf——可选形态）

免手动序列化，类型安全（范本仓现未使用——custom key 均走 Remember 形态，用前先对拍 open_app 缓存先例）：

```go
return dbcache.RememberOf[*model.OpenAPP](ctx, cacher, key, func(ctx context.Context) (*model.OpenAPP, error) {
    return dao.NewOpenAPP().FirstByAppID(ctx, appID)
})
```

### 自定义键（Remember）

需手动 `json.Marshal`/`json.Unmarshal`，仅在需要自定义序列化时使用：

```go
result, err := cacher.Remember(ctx, key, func(ctx context.Context) ([]byte, error) {
    return json.Marshal(record)
})
var record model.OpenAPP
json.Unmarshal(result, &record)
```

缓存键命名格式：`方法标识:业务参数`（如 `byAppID:xxx`、`byUserID:123`）

## 缓存清理

```go
cacher.Clear(ctx, dbcache.ClearWithAll(true))     // 清理全部
cacher.Clear(ctx, dbcache.ClearWithID(id))         // 按主键
cacher.Clear(ctx, dbcache.ClearWithKey(key))       // 按缓存键
cacher.Clear(ctx, dbcache.ClearWithTags(tag))      // 按标签
```

## 依赖方向

`cache → dao`（穿透时委托 DAO 查询），不反向依赖。获取缓存管理器：`global.StringCacheManager()`
