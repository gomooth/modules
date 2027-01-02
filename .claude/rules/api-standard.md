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
```

- 严格按照 `controller -> service -> dao` 三层隔离
- `controller` 仅负责接收请求参数，封装响应，基础参数校验，以及流程流转；传给下层的上下文一律用请求自身的 `c.Request.Context()`（生成基线即此形态）
- `service` 负责业务逻辑实现；能力包（request/response/service 三件套）结构与规则见 [service-standard.md](service-standard.md)
- 请求参数必须实现 `validator.IValidator` 接口

### 域生长规则

- 生长优先级：①**拆子域优先**——域职责扩张（新资源/子域）→ 新建
  `<面>/<子域>/`（router + controller + 镜像 service 三件套），面壳
  `main.go` 后插锚下方加一行组合；②**域内文件弹性兜底**——同质动作多 →
  拆 `controller_<动作组>.go`（同包、同一 `Controller` type），
  service 侧 `request_<x>.go` / `response_<x>.go` 同理；③`router.go`
  恒在（Register 是面壳组合锚点，禁止并入其他文件）
- mooth 相容：gen-api 只写五个固定基线文件、不扫描不清理域目录——
  `controller_*.go` 等手写生长文件对脚手架不可见；重跑 gen-api 默认
  不覆盖与生成结果不同的文件（拒绝先于写盘、非零退出码列明出路；确需
  回骨架加 `--force`，覆盖前原文件备份）；面壳挂载幂等——重跑不触碰手改接线形态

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

### URL 前缀约定（端口隔离模式）

- URL 形态 = `[<端口段>/]<模块段>/<资源>`——**模块段恒存在**；端口段 iff 目录隔离
- 隔离模式是端口级配置（`[server.<port>].isolation`）：`path`=目录隔离（同域名前缀路由，admin/user 缺省）、`domain`=域名隔离（独立域名，openapi 缺省）；非法取值启动报错；改后需重启
- **一切前缀经 `shared/facepath` 的 `Prefix(port, module)` 求值**（挂载闭包期 post-Boot；account 面壳与 mooth 生成面壳同构，禁手写字面前缀）——mooth V6 面壳自带公开组 `public`（无 guard）与受保护组 `protected`，gen-api 默认挂 `protected`、`--public` 挂 `public`（公开端点同持模块段，不落端口根）
- 端口探针（`/ping` `/healthz` `/readyz` `/endpoint`）与静态资源（`/storage/*`）是端口级，无模块段、不随模式变化；`/endpoint` 是请求回显调试端点，仅在非生产环境挂载

## Controller 规则

- `Controller` 是空结构体 `type Controller struct{}`，方法使用指针接收者 `(c *Controller)`
- 参数解析绑定方式：`GET` 用 `ShouldBindQuery`，`POST/PUT` 用 `ShouldBindJSON`
- 请求参数校验委托给 `Request` 的 `Validate()` 方法：返回错误已携带业务 XCode（码 ≠ `xcode.CodeNone`）时经 `validateErr` 出口原样透传（`xerror.AsXError` 成功且 `ErrorCode() != xcode.CodeNone` 即透传），否则用 `xerror.NewXCode(xcode.RequestParamError, err.Error())` 包装；入参不做 HTML 净化，XSS 防线在输出侧（见 `docs/notes.md`「安全警告」），确需净化的富文本字段按路由与字段显式开启
- 路径参数用 `github.com/gomooth/utils` 包工具函数，如 `valutil.Int(ctx.Param("id"))` 等
- 使用 `new(svc.Service)` 实例化 `Service`，不用构造函数（svc 别名导入见 [service-standard.md](service-standard.md)）
- 面内响应用 `lang.NewResponse(ctx, true)` 处理响应（i18n 错误提示经词条翻译，X-Language 生效；shared/lang 共享权威）；account 模块内等价薄壳 `helper.NewResponse(ctx, true)`（模块私有 helper，跨模块勿 import——一律用 shared/lang 形态）
    - 响应方法：`WithError`(错误) / `WithMessage`(简单消息) / `Retrieve`(单个资源) / `Post`(创建/更新) / `ListWithPagination`(分页列表) / `Delete`(删除) 等
- 禁止直接调用 DAO 层

## 路由注册规则

- 域路由在 `<面>/<域>/router.go` 定义，导出 `Register(r gin.IRouter)`；面壳 `main.go` 的后插锚下方 import + 组合调用（面壳 `Register(router *gin.Engine)` 签名不变，由端口运行器经 registry 调用；标记形态与空行约定见 coding-standard「注释约定」）
- 业务域收面壳建好的现成受保护组（不自建安全组合）；认证域（auth）例外：公开+受保护两组域内自建（登录天然公开）
- 受保护组的安全组合**单实现双出口**：account 模块内用 `helper.XXXGuard()` 单点；**其他模块一律经 `account.Facade.UserGuard()/AdminGuard()`（模块间只准 import 对方 facade 根包，archtest 守护）**——`modules/account/adminapi/main.go` 是面壳建组+域收组的范本；openapi 面经 `account.Facade.OpenapiAuth()/OpenapiAuthWithoutSign()`，三方应用上下文用 `account.Facade.ParseOpenAPP(ctx)`（返回 Brief 无密钥）
- **模块面壳禁挂面级中间件**（`router.Use` 零容忍，archtest 守护测试强制）：面级件归端口装配（openapi 面住 `internal/server/openapiport`；user/admin 经 registry 注册——见 [middleware-standard.md](middleware-standard.md) 归属表）。gin `Use` 只覆盖后续注册路由、面挂载序 = modules.go 清单序不可依赖
- mooth 配套（TEMPLATE_LAYOUT_V6 起）：面壳前缀经 facepath、预建公开组与受保护组；gen-api 默认挂 `protected`（fail-secure），显式公开端点用 `--public` 旗标挂**公开组 `public`**（同模块命名空间，不挂裸 router）；旧形态面壳（public/protected 双组声明不完整）跑 gen-api 触发升级门禁（硬报错不静默降级）
- API 端点命名严格遵循 RESTful 资源命名风格：
    - 资源名用复数名词（如：tokens, passwords, users, files）
    - 操作通过 HTTP Method + 资源名表达，不用动词
    - 路径参数用 `:id`、`:genre`、`:business` 等单数名词
