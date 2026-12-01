---
paths:
  - "/modules/*/userapi/**"
  - "/modules/*/adminapi/**"
  - "/modules/*/openapi/**"
---

# API 开发规则

## API 分层规则

```
modules/<模块>/<面>/<域>/                    # 域目录（面侧；生成基线 2 件，生长见「域生长规则」）
  router.go       # 路由分组（导出 Register(gin.IRouter)；恒在——面壳组合锚点）
  controller.go   # 控制器
modules/<模块>/internal/service/<面>/<域>/   # 能力包（镜像；生成基线 3 件）
  request.go      # 请求参数模型
  response.go     # 响应模型
  service.go      # 业务逻辑
```

- 严格按照 `controller -> service -> dao` 三层隔离
- `controller` 仅负责接收请求参数，封装响应，基础参数校验，以及流程流转
- `service` 负责业务逻辑实现
- 请求参数必须实现 `validator.IValidator` 接口

### 域生长规则

- 生长优先级：①**拆子域优先**——域职责扩张（新资源/子域）→ 新建
  `<面>/<子域>/`（router + controller + 镜像 service 三件套），面壳
  `main.go` NOTE 锚加一行组合；②**域内文件弹性兜底**——同质动作多 →
  拆 `controller_<动作组>.go`（同包、同一 `Controller` type），
  service 侧 `request_<x>.go` / `response_<x>.go` 同理；③`router.go`
  恒在（Register 是面壳组合锚点，禁止并入其他文件）
- mooth 相容：gen-api 只写五个固定基线文件、不扫描不清理域目录——
  `controller_*.go` 等手写生长文件对脚手架不可见；**域一旦手写生长，
  不再对它重跑 gen-api**（会覆盖基线文件回骨架；路由挂载幂等——面壳
  已挂载检测使命重跑不触碰手改接线形态）

### 端口选择规则：user / admin / openapi

新接口必须先判断归属端口（面），避免业务实现错位：

| 判断维度 | 用户端（`userapi`，:8000） | 管理端（`adminapi`，:8001） | 开放面（`openapi`，:8002） |
|---------|---------------------------|----------------------------|---------------------------|
| **服务对象** | 自有产品的前端/内部系统（C 端用户） | 自有产品的运营后台（ToB 运营） | 外部第三方应用（OpenAPP） |
| **认证方式** | JWT + 角色权限（RoleUser） | JWT + 角色权限（RoleSuper） | AppID + SHA1 签名 |
| **典型场景** | C 端用户操作 | 管理后台运营 | 三方数据推送、开放能力对接 |

**选择原则：**
- 面向**登录用户**（人）的接口 → `modules/<模块>/userapi/`
- 面向**管理后台**（ToB 运营）→ `modules/<模块>/adminapi/`
- 面向**第三方应用**（机器，AppID 签名）→ `modules/<模块>/openapi/`
- 犹豫时问自己：调用方是"用户登录后操作"、"管理员运营"还是"应用签名调用"？

### 端口命名规则：
  - `admin` - ToB，管理后台
  - `user`  - ToC，用户端口

### URL 前缀约定（端口隔离模式）

- URL 形态 = `[<端口段>/]<模块段>/<资源>`——**模块段恒存在**；端口段 iff 目录隔离
- 隔离模式是端口级配置（`[server.<port>].isolation`）：`path`=目录隔离（同域名前缀路由，admin/user 缺省）、`domain`=域名隔离（独立域名，openapi 缺省）；非法取值启动报错；改后需重启
- **一切前缀经 `shared/facepath` 的 `Prefix(port, module)` 求值**（挂载闭包期 post-Boot；account 面壳与 mooth 生成面壳同构，禁手写字面前缀）——mooth V6 面壳自带公开组 `public`（无 guard）与受保护组 `protected`，gen-api 默认挂 `protected`、`--public` 挂 `public`（公开端点同持模块段，不落端口根）
- 端口探针（`/ping` `/healthz` `/readyz` `/endpoint`）与静态资源（`/storage/*`）是端口级，无模块段、不随模式变化

## 分层校验规则

- **简单类型校验**（格式、范围、枚举等纯语法/类型检查）在 `request` 和 `controller` 中完成
- **数据依赖校验**（需要通过 DAO 查库才能判定的校验）在 `service` 中完成
- `controller` 向 `service` 传递已解析的参数，`service` 不做格式解析
- `controller`，`service` 禁止有状态，应该通过 func args 显式传递
- 多端口共用的 `service` 逻辑应该提升到根 `domain` 下

## Controller 规则

- `Controller` 是空结构体 `type Controller struct{}`，方法使用指针接收者 `(c *Controller)`
- 参数解析绑定方式：`GET` 用 `ShouldBindQuery`，`POST/PUT` 用 `ShouldBindJSON`
- 请求参数校验委托给 `Request` 的 `Validate()` 方法，并使用 `xerror.NewXCode(xcode.RequestParamError, err.Error())` 包装
- 路径参数用 `github.com/gomooth/utils` 包工具函数，如 `valutil.Int(ctx.Param("id"))` 等
- 使用 `new(service)` 实例化 `Service`，不用构造函数
- 面内响应用 `lang.NewResponse(ctx, true)` 处理响应（i18n 错误提示经词条翻译，X-Language 生效；shared/lang 共享权威）；account 模块内等价薄壳 `helper.NewResponse(ctx, true)`（模块私有 helper，跨模块勿 import——一律用 shared/lang 形态）
    - 响应方法：`WithError`(错误) / `WithMessage`(简单消息) / `Retrieve`(单个资源) / `Post`(创建/更新) / `ListWithPagination`(分页列表) / `Delete`(删除) 等
- 禁止直接调用 DAO 层

## Request 规则

- Request 结构体私有（小写开头），并以 `函数名 + Request` 命名（如：`createTokenRequest`），
- GET 参数用 `form` tag，POST/PUT 参数用 `json` tag
- 列表请求嵌入可以直接 `httpmodel.SearchRequest`（含 Start/Limit/Sort 等）
- 业务校验写在 `Validate()` 方法中，用 `xerror.New("中文提示")`
- 修改请求可嵌入创建请求复用字段和校验

## Response 规则

- Response Entity 结构体私有（entity），通过 Controller 返回给 restful 框架
- 可通过嵌入 `httpmodel.ResponseModel` 提供 ID、CreatedAt 等通用字段
- `json` tag 用小驼峰命名（avatarUrl、currentRole）
- `copy` tag 对应 model 字段名，支持 `.String` 等方法调用形式
- `omitempty` 只用于可能为空的字段（如 profile）

## Service 规则

- `Service` 是空结构体 `type service struct{}`
- 方法第一个参数为 `context.Context`
- `Service` 不持有状态，每次通过 `new(service)` 实例化
- **禁止 Service 直接使用 `*gorm.DB`（含 `global.Database()`、`db.WithContext`、`db.Transaction`）**——分层契约：DB 操作全部落 DAO（`repository-standard.md` 的「原始模式」=DAO 层事务方法）；**复杂事务/多表原子操作下沉为 DAO 方法**（service 转调+缓存失效挂尾），service 层只见领域语义与编排
- DAO 通过工厂函数获取：`pdao.NewUser()`、`pdao.NewVWUser()`
- DAO 错误必须用 `xerror.WrapWithXCode` 包装成业务错误码，禁止泄漏数据库细节
- 使用 `dbquery.NewQuery(filter, options...)` 构建查询选项
- `Model → Response Entity` 转换用 `xcopy.Copy`
- 禁止 `Service` 直接使用 `*gorm.DB`，必须通过 DAO 层

### Service 错误处理

Service 层**必须包装 DAO 层错误**，不对外暴露数据库细节，对用户提供友好提示。需要前端特殊处理的错误，在 `shared/ecode/error_code.go（通用码）与 modules/<模块>/internal/ecode（模块码）` 中定义业务错误码：

```go
// shared/ecode/error_code.go（通用码）与 modules/<模块>/internal/ecode（模块码）
var (
    // 请求相关 (3xxx)
    ErrorBadRequest   = xcode.NewWithMessage(3001, "请求数据错误或不存在")
    ErrorSavedData    = xcode.NewWithMessage(3004, "数据保存失败")
    ErrorRecordExist  = xcode.NewWithMessage(3005, "数据已存在")

    // 认证相关 (4xxx)
    ErrorAuthParams   = xcode.NewWithMessage(4000, "账号或密码错误")
    ErrorAuthFailed   = xcode.NewWithMessage(4001, "授权登录失败")
)
```

包装方式区分：

```go
// 包装 DAO 错误，隐藏数据库细节
record, err := pdao.NewUser().First(ctx, id)
if err != nil {
    return nil, xerror.WrapWithXCode(err, ecode.ErrorBadRequest)
}

// 纯业务逻辑错误，直接返回 ecode
return nil, xerror.WithXCode(ecode.ErrorAuthParams)

// 需要保留原始错误的场景（如日志排查），用 Wrap
return nil, xerror.WrapWithXCode(err, ecode.ErrorSavedData)
```

新增错误码在 `shared/ecode/error_code.go（通用码）与 modules/<模块>/internal/ecode（模块码）` 的 `// NOTE:` 之后按分类递增（编号规则见 [coding-standard.md](coding-standard.md)）。

## 路由注册规则

- 域路由在 `<面>/<域>/router.go` 定义，导出 `Register(r gin.IRouter)`；面壳 `main.go` 的 NOTE 锚处 import + 组合调用（面壳 `Register(router *gin.Engine)` 签名不变，由端口运行器经 registry 调用）
- 业务域收面壳建好的现成受保护组（不自建安全组合）；认证域（auth）例外：公开+受保护两组域内自建（登录天然公开）
- 受保护组的安全组合**单实现双出口**：account 模块内用 `helper.XXXGuard()` 单点；**其他模块一律经 `account.Facade.UserGuard()/AdminGuard()`（R2：模块间只准 facade 根包）**——`modules/account/adminapi/main.go` 是面壳建组+域收组的范本；openapi 面经 `account.Facade.OpenapiAuth()/OpenapiAuthWithoutSign()`，三方应用上下文用 `account.Facade.ParseOpenAPP(ctx)`（返回 Brief 无密钥）
- **模块面壳禁挂面级中间件**（`router.Use` 零容忍，archtest R9 守护）：面级件归端口装配（openapi 面住 `internal/server/openapiport`；user/admin 经 registry 注册——见 [architecture-standard.md](architecture-standard.md) middleware 归属表）。gin `Use` 只覆盖后续注册路由、面挂载序 = modules.go 清单序不可依赖
- mooth 配套（TEMPLATE_LAYOUT_V6 起）：面壳前缀经 facepath、预建公开组与受保护组；gen-api 默认挂 `protected`（fail-secure），显式公开端点用 `--public` 旗标挂**公开组 `public`**（同模块命名空间，不挂裸 router）；旧形态面壳（public/protected 双组声明不完整）跑 gen-api 触发升级门禁（硬报错不静默降级）
- API 端点命名严格遵循 RESTful 资源命名风格：
    - 资源名用复数名词（如：tokens, passwords, users, files）
    - 操作通过 HTTP Method + 资源名表达，不用动词
    - 路径参数用 `:id`、`:genre`、`:business` 等单数名词

### 禁止在循环内调用 DAO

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
