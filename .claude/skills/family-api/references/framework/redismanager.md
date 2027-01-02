# framework/redismanager

Redis 连接注册表：按名字注册/注销/获取 `*redis.Client`，`List` 枚举、`CloseAll` 统一关闭。内存实现 `NewMemoryManager`，接口 `IRedisManager`。

## 何时用 / 何时不用

qst `global.Redis()` 的底层件：平台装配层（initRedis/initCache）已把主连接、两端会话、缓存存储与 `[[data.redis.connects]]` 具名连接统一注册，业务代码一律经 `global.Redis().Get(<连接名>)` 取用，不直接 import 本包；需要「多个命名 Redis 连接」的簿记与集中关闭（多库、测试派生连接注入）时才用。本包只做名字 → 连接的登记，不负责建连与探活（建连在调用方，`github.com/redis/go-redis/v9`）。

## 陷阱

- `Register` 对重名是 **last-write-wins（不报错、静默顶替）**——重名检测是调用方装配 init 的职责（qst `initRedis` 先行校验：内置名保留、connects 彼此及与内置名重名启动报错；静默顶替会把取用方误路由到错误实例）。
- `CloseAll` 关闭所有连接**并清空注册表**，此后 `Get` 返回 not found（fail-fast，不留已关闭的死连接句柄）——qst 把它挂进释放链，Release 之后组件再取用即报错，勿当成「可重连」语义。
- `Register` 在 **Ping 之后**：管理器只登记不探活，qst 装配侧「Ping 成功才入管理器」（探活失败整体失败，不留半只死连接）；自行 Register 未探活的 client 不会得到任何报错，首次命令才失败。

## 最小示例

```go
mgr := redismanager.NewMemoryManager()
_ = mgr.Register("main", client)
got, err := mgr.Get("main")
names := mgr.List()
defer func() { _ = mgr.CloseAll() }()
```

## 签名
`go doc -all github.com/gomooth/framework/redismanager`
