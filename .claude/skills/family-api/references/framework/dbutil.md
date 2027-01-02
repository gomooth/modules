# framework/dbutil

数据库连接建立与生命周期：`Connect`（DSN + 驱动，内部缓存连接）、`ConnectWithContext`、`ConnectWithReconnect`（强制重建）、`Close`/`CloseAll`；自定义方言与 GORM 插件经 `ConnectOption` 注入。

## 何时用 / 何时不用

平台装配层统一建连的底座（本仓 `internal/global` 持有）：模块侧取 `*gorm.DB` 后交给 `dbrepo` 的 DAO/Searcher，不自行建连。连接的名字簿记不在这层（多命名连接用 `dbmanager`）。测试自建库、独立工具需要直接 `gorm.DB` 时也可用。

### dbutil/sqlite
> 使用方零引用，用前评估收益。

纯 Go SQLite 方言（派生自 gorm.io/driver/sqlite v1.6.0，MIT）：驱动由 mattn/go-sqlite3 换 modernc.org/sqlite（无 CGO）。相对上游四处补丁：DriverName 缺省 "sqlite"、错误 Translate 断言 modernc 类型（配 `dberror` 分类）、DSN 缺省补 busy_timeout、migrator 重建表按原名重建。`Open(dsn)`/`New(Config)` 产 `gorm.Dialector`。与上游同步方式：覆盖文件后重打上述补丁。

## 陷阱

- `ConnectWith` 已废弃：改用 `Connect(option, ConnectWithGORMDialector(dialect))`。
- 连接断开后 `Connect` 仍命中缓存连接，须显式 `ConnectWithReconnect` 重建。

## 最小示例

```go
db, err := dbutil.Connect(&dbutil.Option{
    Name:   "main",
    Config: &dbutil.ConnectConfig{Dsn: dsn, Driver: "mysql", MaxIdle: 10, MaxOpen: 100, MaxLifeTime: 3600},
}, dbutil.WithGORMPlugin(otelPlugin))
defer func() { _ = dbutil.CloseAll() }()
```

## 签名
`go doc -all github.com/gomooth/framework/dbutil`
`go doc -all github.com/gomooth/framework/dbutil/sqlite`
