---
paths:
  - "/modules/*/internal/service/**"
  - "/modules/*/internal/ecode/**"
---

# Service 能力包开发规则

能力包（模块私有 service 层）的结构与规则。面侧（controller/router/端口选择/路由注册）规则见 [api-standard.md](api-standard.md)。

## 能力包结构

```
modules/<模块>/internal/service/<面段>/<域>/   # 能力包三件套（生成基线）
  request.go      # 请求参数模型
  response.go     # 响应模型
  service.go      # 业务逻辑
```

**能力包面段与面目录命名不同**（勿照面目录直译）：

| 面 | 面侧目录（public） | 能力包面段（internal） |
|---|---|---|
| 用户端 | `userapi/` | `user/` |
| 管理端 | `adminapi/` | `admin/` |
| 开放面 | `openapi/` | `openapi/` |

多面共用的 service 逻辑提升到面无关位置 `internal/service/<域>/`（不带面段）。

## 分层校验规则

- **简单类型校验**（格式、范围、枚举等纯语法/类型检查）在 `request` 和 `controller` 中完成
- **数据依赖校验**（需要通过 DAO 查库才能判定的校验）在 `service` 中完成
- `controller` 向 `service` 传递已解析的参数，`service` 不做格式解析
- `controller`，`service` 禁止有状态，应该通过 func args 显式传递

## Request 规则

- Request 结构体**导出**（大写开头）——request 定义在能力包、controller 在面域包，跨包引用必须导出；以 `函数名 + Request` 命名（如：`CreateTokenRequest`）
- GET 参数用 `form` tag，POST/PUT 参数用 `json` tag
- 列表请求嵌入可以直接 `httpmodel.SearchRequest`（含 Start/Limit/Sort 等）
- 业务校验写在 `Validate()` 方法中（满足 `validator.IValidator` 接口，`github.com/gomooth/framework/validator`），用 `xerror.New("中文提示")`
- 修改请求可嵌入创建请求复用字段和校验

## Response 规则

- Response Entity 结构体**导出**，域内统一 `Entity` 或 `函数名 + Entity` 形态（如 `Entity`、`TokenEntity`）
- 可通过嵌入 `httpmodel.ResponseModel` 提供 ID、CreatedTime/UpdatedTime 等通用字段
- `json` tag 用小驼峰命名（avatarUrl、currentRole）
- `omitempty` 只用于可能为空的字段（如 profile）

## Service 规则

- `Service` 是空结构体 **`type Service struct{}`（导出）**——controller 跨包引用，每次 `new(svc.Service)` 实例化，不用构造函数
- import 能力包带 `svc` 别名（`svc "server-api/modules/<模块>/internal/service/<面段>/<域>"`）；与既有名冲突或多包共存时用 `<模块>svc`（先例 audit：`auditsvc`）
- 方法第一个参数为 `context.Context`
- `Service` 不持有状态
- **禁止 Service 直接使用 `*gorm.DB`（含 `global.Database()`、`db.WithContext`、`db.Transaction`）**——分层契约：DB 操作全部落 DAO（`repository-standard.md` 的「原始模式」=DAO 层事务方法）；**复杂事务/多表原子操作下沉为 DAO 方法**（service 转调+缓存失效挂尾），service 层只见领域语义与编排
- DAO 通过工厂函数获取：`dao.NewUser()`、`dao.NewVWUser()`
- DAO 错误必须用 `xerror.WrapWithXCode` 包装成业务错误码，禁止泄漏数据库细节
- 使用 `dbquery.NewQuery(filter, options...)` 构建查询选项
- 分页换算走家族现成件：page/pageSize 请求形态经 `pager.ParsePage(page, size, maxPage, maxSize)` 换算为 offset/limit（缺省与越界收敛由它统一承载，返回错误时映射业务码），Start/Limit 请求形态直接 `dbquery.WithOffsetPage(start, limit)`
- `Model → Response Entity` 转换写包级私有显式函数 `toEntity`（字段来源可见、编译期类型检查，方法调用直接写 `m.StateText()`），禁止引入反射复制库

### Service 错误处理

Service 层**必须包装 DAO 层错误**，不对外暴露数据库细节，对用户提供友好提示。需要前端特殊处理的错误，在 `shared/ecode/error_code.go`（通用码）与 `modules/<模块>/internal/ecode`（模块码）中定义业务错误码。

**构造器按「错误归谁」选择**（`gomooth/xerror/xcode`）——客户端语义错用 `NewWithHTTPStatus` 出 4xx，服务端内部错用 `NewWithMessage`：

```go
// shared/ecode/error_code.go（通用码）与 modules/<模块>/internal/ecode（模块码）
var (
    // 请求相关 (100xx)：客户端语义错 → NewWithHTTPStatus + 4xx
    ErrorBadRequest   = xcode.NewWithHTTPStatus(10001, http.StatusBadRequest, "请求数据错误或不存在")
    ErrorRecordExist  = xcode.NewWithHTTPStatus(10005, http.StatusBadRequest, "数据已存在")
    // 认证相关 (101xx)
    ErrorAuthParams   = xcode.NewWithHTTPStatus(10100, http.StatusUnauthorized, "账号或密码错误")

    // 服务端内部错 → NewWithMessage
    ErrorSavedData    = xcode.NewWithMessage(10004, "数据保存失败")
)
```

包装方式区分：

```go
// 包装 DAO 错误，隐藏数据库细节
record, err := dao.NewUser().First(ctx, id)
if err != nil {
    return nil, xerror.WrapWithXCode(err, ecode.ErrorBadRequest)
}

// 纯业务逻辑错误，直接返回 ecode
return nil, xerror.WithXCode(ecode.ErrorAuthParams)

// 需要保留原始错误的场景（如日志排查），用 Wrap
return nil, xerror.WrapWithXCode(err, ecode.ErrorSavedData)
```

新增错误码在 `shared/ecode/error_code.go`（通用码）与 `modules/<模块>/internal/ecode`（模块码）按分类沿锚递增——shared 通用码插前插锚上方、模块码插后插锚下方（编号规则与锚方向见 [ecode-lang-standard.md](ecode-lang-standard.md)；标记形态与空行约定见 coding-standard「注释约定」）。

## 禁止在循环内调用 DAO

for/range 循环体内不得调用 DAO 工厂或执行查询（`dao.NewXxx()`、`db.Raw` 等）——N+1 查询与连接开销。正确形态：循环外一次性批量预取（`IN` 集合/`Pluck` 预载），循环内纯内存过滤与组装：

```go
// 好：循环外批量取，循环内组装
ids := make([]uint, 0, len(items))
for _, it := range items { ids = append(ids, it.ID) }
perms, err := dao.NewPermission().ListByIDs(ctx, ids) // 循环外一次
for _, p := range perms { ... }

// 禁止：循环内逐次查询
for _, it := range items {
    p, _ := dao.NewPermission().First(ctx, it.ID) // N+1
}
```

循环内的条件分支若需查询（如按条件选数据源），先纯内存判定条件、循环外取数。
