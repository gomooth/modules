# xerror

结构化错误处理：`XError`（错误码 + HTTP 状态 + 调用栈 + 上下文 Field + 客户端消息本地化）构造/Wrap/判断族；`xcode` 错误码注册表；`ecode` 多端口客户端消息仓库。模板业务代码高频件：`xerror.Wrap`/`xerror.Errorf` 承载几乎所有业务错误。

## 何时用 / 何时不用

业务错误一律 xerror 构造（构造器/Wrap 系），判断用 `IsErrorCode`/`IsXCode`/`AsXError`/`RootCause`，上下文字段用 `xerror.F(key, value)`。边界：数据库错误分类在 framework/dberror（配 `DBDuplicateEntry` 等 xcode 码）；响应侧词条化在 pkg/http/restful（restful 篇）；错误码号段分区与词条登记见 `.claude/rules/ecode-lang-standard.md`（本篇不重复）。`ecode`（客户端消息本地化仓库）模板零直接引用——经 restful/lang 间接触达。

## 陷阱

- xcode 码分段硬约束：系统保留 -1000~9999（init 后锁定，`Register` 禁止触碰），业务码 >= 10000 经 `Register`；码已存在 panic。模板号段分区（5 位自建/6 位市场）见 ecode-lang-standard。
- `Override` 只影响后续经注册表查找创建的 XCode——已创建的 XError/XCode 变量不受影响；可撤销的覆盖用 `Snapshot`/`Restore`（最多 64 个快照，超限淘汰最旧）。
- `Wrap` 系继承内层 fields；对外响应要清洗敏感字段用 `WrapSanitize`（不继承）。
- `New` 是纯消息错误：code = `CodeNone`(-1)、httpStatus 500——要带码用 `NewCode`/`NewXCode`。
- `RootCause` 对多错误链（errors.Join/JoinXErrors）只递归第一个分支，其他分支可能遗漏。
- `IsErrorCode`/`IsXCode` 支持 Unwrap 链与多错误链逐层查找——错误码一致即视为一致，消息可以不同。
- ecode `Repository` 契约：码不存在返回空切片而非 nil；`FindMessage` 优先级 指定客户端消息 > 默认消息 > fallback，repo 为 nil 直接回 fallback。

## 最小示例

```go
// 业务错误：包装底层错误 + 上下文字段（fields 沿 Wrap 链继承）
err := xerror.Wrapf(dbErr, "create order failed").WithFields(xerror.F("order_no", no)) // Wrap 系均继承内层 fields

// 错误判断（沿链逐层查找，码一致即命中）
if xerror.IsErrorCode(err, xcode.DBRecordNotFound) { ... }

// 根因提取
root := xerror.RootCause(err)
```

## 高频签名

```go
// 构造
func New(message string) XError
func Errorf(format string, args ...any) XError
func NewCode(code int, message string) XError
func NewCodef(code int, format string, args ...any) XError
func NewXCode(code xcode.XCode, message ...string) XError
func NewXCodef(code xcode.XCode, format string, args ...any) XError
// Wrap 系（均返回 XError）
func Wrap(err error, message string) XError
func Wrapf(err error, format string, args ...any) XError
func WrapWithCode(err error, code int) XError
func WrapWithXCode(err error, code xcode.XCode) XError // httpStatus 与消息都取自 XCode
func WrapStatus(err error, code xcode.XCode) XError    // httpStatus 取 XCode，消息保留原始
func WrapSanitize(err error, message string) XError    // 不继承内层 fields
func WithMessage(err error, message string) XError     // 等同 Wrap
func WithStackX(err error) XError
// 判断与提取
func IsErrorCode(err error, code int) bool
func IsXCode(err error, code xcode.XCode) bool
func AsXError(err error) (XError, bool)
func RootCause(err error) error
func F(key string, value any) Field
func CollectCodes(err error) []int
// xcode：NewWithMessage(code, message) / NewWithHTTPStatus(code, httpStatus, message)
//         NewFromRegistry(code, message)（继承注册表 httpStatus）/ Register(codes ...XCode)
//         WithHttpStatus(xc, httpStatus) / WithMessage(xc, message)
```

## 签名
`go doc -all github.com/gomooth/xerror`
`go doc -all github.com/gomooth/xerror/xcode`
`go doc -all github.com/gomooth/xerror/ecode`
