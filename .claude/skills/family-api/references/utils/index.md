# utils

gomooth 通用工具合集（github.com/gomooth/utils）：七个零依赖子包，按需 import 子包，无根包 API。

## 何时用 / 何时不用

纯函数工具（位运算/文件/雪花 ID/切片/命名转换/密码哈希/类型转换与指针）——无框架耦合，任何层可用；带业务语义的实现（密码策略、ID 前缀规则等）落模块，不进 utils。「家族优先」的正向约束见 `.claude/rules/coding-standard.md`。

### bitutil
> 使用方零引用，用前评估收益。

无符号整数位读写：`SetBit`/`ClearBit`/`ToggleBit`/`HasBitAt`（pos 0-based 从右数；超类型位宽安全——置位返回原值、检查返回 false）。
`go doc -all github.com/gomooth/utils/bitutil`

### fsutil

文件判断（`Exist`/`IsDir`/`PathExist`）、复制（`Copy`/`CopyFile`/`CopyPath`）、清理（`Clear`：文件删文件、目录清空保壳，默认不跟随符号链接）、下载（`Download` 缺省 30s 超时）、大文件分块读（`BlockRead`）、base64 读（`Read2Base64`/`Read2Base64Writer`）、七牛 hash（`QiNiuHash`）。
`go doc -all github.com/gomooth/utils/fsutil`

### idgen

64 位雪花 ID（41bit 毫秒，纪元 2026-01-01 + 10bit 机器 + 12bit 序列）：`NewSnowflake(workerID)`（0-1023，越界报错）+ `g.Next()`（并发安全；时钟回拨借上次时间戳续发，单调不阻塞）。
`go doc -all github.com/gomooth/utils/idgen`

### sliceutil

切片去重（`Unique` 保序 / `UniqueUnordered` 不保序）与 Fisher-Yates 打乱（`Shuffle`）。
`go doc -all github.com/gomooth/utils/sliceutil`

### strutil
> 使用方零引用，用前评估收益。

命名风格互转：`Camel`（xx_yy→XxYy）/`Snake`（XxYy→xx_yy，HTMLElement→html_element）。
`go doc -all github.com/gomooth/utils/strutil`

### userutil

bcrypt 密码哈希：`Sum` 加密、`Check` 校验、`CheckWithError` 区分「密码不匹配」与「哈希格式损坏」；超 72 字节报 `ErrPasswordTooLong`。
`go doc -all github.com/gomooth/utils/userutil`

### valutil

类型转换与指针/零值：`Int`/`Bool`（失败回零值）、`IntWith`/`BoolWith`（失败回默认）、`MustInt`/`MustBool`（失败回 error）、`Ptr`/`Val`、`SlicePtr`/`SliceVal`、`IsNil`、随机（`Rand`/`SecureRand`/`RandAlphanum`/`RandSafeAlphanum`）。
`go doc -all github.com/gomooth/utils/valutil`

## 陷阱

- `idgen`：同 workerID 的两个实例序列独立必撞 ID——多实例部署必须各持不同 workerID；生成器无库级全局态，进程单例由持有方自持（模板经全局组件薄持）。
- `userutil`：bcrypt 只用前 72 字节（超长静默截断）；`Sum`/`Check` 自动忽略前后空白；`Check` 无法区分密码错误与哈希格式损坏。
- `fsutil.BlockRead` 的 handle 收到的 []byte 下次迭代被复用——要保留数据在 handle 内复制。
- `valutil.SlicePtr` 返回的指针指向原切片底层数组——改指针指向的值会改原切片。
- `valutil.Rand` 的 max <= min 返回 min 不报错；`MustBool` 对 NaN/Inf 与非数值字符串返回 error。

## 最小示例

```go
g, err := idgen.NewSnowflake(1) // 进程唯一实例；多实例各持不同 workerID
id := g.Next()

hash, err := userutil.Sum(password)
ok := userutil.Check(input, hash)

p := valutil.Ptr(42)            // *int
v := valutil.Val(p)             // 42（nil 安全回零值）
n := valutil.IntWith("abc", 7)  // 7（转换失败回默认值）
```

## 签名
`go doc -all github.com/gomooth/utils/bitutil`
`go doc -all github.com/gomooth/utils/fsutil`
`go doc -all github.com/gomooth/utils/idgen`
`go doc -all github.com/gomooth/utils/sliceutil`
`go doc -all github.com/gomooth/utils/strutil`
`go doc -all github.com/gomooth/utils/userutil`
`go doc -all github.com/gomooth/utils/valutil`
