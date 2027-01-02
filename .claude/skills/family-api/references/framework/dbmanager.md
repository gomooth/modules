# framework/dbmanager

数据库连接注册表：按名字注册/注销/获取 `*gorm.DB`，`List` 枚举、`CloseAll` 统一关闭。内存实现 `NewMemoryManager`。

## 何时用 / 何时不用

需要「多个命名连接」的簿记与集中关闭（多库、测试派生库）时用。本包只做名字 → 连接的登记，不负责建连（建连在 `framework/dbutil`）；单库场景通常由平台装配层直接建连持有，不经过它。

## 陷阱

暂无记录。

## 最小示例

```go
mgr := dbmanager.NewMemoryManager()
_ = mgr.Register("main", db)
got, err := mgr.Get("main")
names := mgr.List()
defer func() { _ = mgr.CloseAll() }()
```

## 签名
`go doc -all github.com/gomooth/framework/dbmanager`
