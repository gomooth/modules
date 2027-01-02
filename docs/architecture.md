# 架构说明

## 形态

**领域模块化单体（modular monolith）**：领域为一级隔离轴（`modules/`），
端口是薄装配面（可同进程可分进程——部署决策而非架构决策），
跨模块协作 = facade 同步只读 + 共享 DB + Kafka；无跨进程业务调用。
将某模块搬出进程 + 独立 DB + 网络接口调用 = 拆微服务（逃生门，非默认）。

## 目录结构

```
├── cmd/server/main.go       # 唯一二进制入口；-mode 选运行形态；装配经 modules 清单
├── modules/                 # ★ 领域模块 = 职责分工一级轴
│   ├── account/             # 用户·角色·权限（模板自带）
│   │   ├── userapi/         # 面（public，薄）：面壳 main.go + 域子包（router+controller）（生成基线，生长规则见 .claude/rules/api-standard.md「域生长规则」）
│   │   ├── adminapi/        # 面向管理端（面壳组合 facepath 前缀受保护组喂业务域）
│   │   │   └── oidc/        # OIDC 统一身份认证登录域（身份源/绑定/回调 15 路由；[modules.account.oidc].enabled 门控缺省关——关闭态路由不挂、豁免不登记）
│   │   ├── openapi/         # 三方开放面（面壳 + signatures/ 域：OpenAPP 签名自检；端口探针归装配层注册）
│   │   ├── internal/        # 模块私有（编译器强制对外不可见）
│   │   │   ├── service/     # 能力包（嵌套 user/admin/openapi × 域，与 mooth 一致；
│   │   │   │                #   request/response + 业务逻辑；互不依赖；
│   │   │   │                #   与 <面>/<域>/ 镜像——域完整栈 = 面包 + 镜像能力包；
│   │   │   │                #   auth/session_admin.go = 管理面会话差异件单点（两个面段消费方住面无关包——archtest R3 面段互不依赖））
│   │   │   ├── model/ dao/ cache/ attr/ filter/ ecode/
│   │   │   ├── oidc/        # OIDC 协议客户端纯库包（Discovery/id_token 验签/PKCE 授权地址；FakeClient 测试缝）
│   │   │   └── helper/ middleware/（openapi/：面专属件——签名/鉴权；HTTP 缓存件：受保护路由挂守卫链尾、公开路由经 registry 面级件挂载）
│   │   ├── facade.go        # IFacade 接口 + var Facade 单例 + 私有实现（跨模块唯一契约）
│   │   ├── seed.go          # 管理员种子（经 registry.BootHook 挂载）
│   │   ├── migrate.go       # 模块迁移登记（基线闭包 RegisterMigration / 具名 RegisterMigrationVersioned）
│   │   └── module.go       # (m *module) Register()：三面路由 + 迁移/启动钩子；Release() 配对释放；var Module 出口
│   ├── audit/               # 操作审计（模块化范本：平台能力长成域——机制经 registry 面级件反转挂载；consumer/ 领域审计事件落库，topic 契约在 shared/events）
│   ├── system/              # 系统域（开放能力族：openapi times / adminapi versions；无表纯查询，无码零词条）
│   ├── example/             # 示例模块（脚手架范本：job/command/三引擎消费者/facade 示范；adminapi/stream 为 SSE 端点范本）
│   └── modules.go           # fwmod.IModule（framework/module 包）切片循环装配，Register + Release 双向闭环（mooth 独占维护，无人手工编辑）
├── internal/                # 平台层（零模块 import，archtest 守护强制）
│   ├── bootstrap/           # 装配：initialize → 迁移 → BootHooks → Manager Run → global.Release
│   ├── config/              # TOML 解析 + atomic 热重载（Swap/Current）
│   ├── database/            # RWMutex 连接注册表 + 统一迁移入口（AutoMigrateWithComment）+ 具名迁移执行器 Migrator
│   ├── httpserver/          # 端口共用：Setup 中间件链 / Runner 生命周期壳 / 错误上报
│   ├── logger/ registry/ mqhelper/ secrets/ archtest/
│   ├── store/               # 平台持久化 store 子树（gorm 不出平台层）
│   │   ├── failedstore/     # 失败任务/消费落库（job 失败记录）
│   │   └── langstore/       # 语言包持久化（langs 表）
│   ├── global/              # 配置/日志/DB/Redis/缓存/锁门面 accessor
│   └── server/              # 运行器子树（包独立）
│       ├── userport/        # :8000 用户端（JWT，会话 DB10）
│       ├── adminport/       # :8001 管理端（JWT，会话 DB11，键空间隔离）
│       ├── openapiport/     # :8002 三方开放面（AppID+签名）
│       ├── crontab/         # cron 运行器（registry.Jobs；防重入 + 日志/失败落库/超时包装）
│       └── queuer/          # 消费运行器（[consumer].engine 决定 redis/kafka）
├── shared/                  # 跨领域横切（零 gorm：持久化归平台 store / 模块）
│   ├── lang/                # i18n 纯逻辑（加载器+lang:reload 命令，表经 langstore；词条 lang/langs/）
│   ├── health/              # 健康检查领域 + api/（每端口挂载）
│   └── ecode/               # 通用语义码 100xx/101xx（族平台 10 段）
└── storage/                 # 配置/日志/静态资源
```

## 依赖方向与 import 白名单

```
装配层（cmd + modules/modules.go）→ modules → shared → internal(平台)
```

| 调用方 | 只准 import |
|---|---|
| 平台 `internal/*` | **禁止 import 任何模块**（零例外） |
| 面壳 `modules/*/userapi` 等 | 本模块 `internal/service/*` + 平台 + shared |
| `internal/service/*` 能力包 | 互不依赖；各依赖本模块 model/dao + 平台 + shared |
| 其他模块 | **只准 import 对方 facade 根包**（`server-api/modules/<name>`） |
| 业务包（`modules/*/internal/**`） | 不依赖任何面 |
| 装配层（cmd、modules 清单） | 各模块 `Module` 实例（`fwmod.IModule`，唯一豁免点） |

以上由 `internal/archtest` 守护测试强制（基于直接 import 图）（守护测试：`TestPlatformNoModuleImport`、`TestCrossModuleOnlyFacade`、`TestBusinessNoFaceImport`、`TestFacesDoNotImportFaces`、`TestModuleUsageOnlyInManifest`、`TestServicePackagesIsolated`、`TestModuleRootProtocol`）——合成违例用例防守护空转见各 `TestCheck*Synthetic` 族。

各模块 `facade.go` 的契约形状由 `TestFacadeShapeLocked` 守护，两层规则：**结构协议**（恰一行 `fwmod.IFacade` 嵌入 + `var Facade IFacade = &facade{}` 单例出口）对全部模块生效——脚手架产出的门面天然合规；**签名冻结**按模块登记（`internal/archtest/facade_shape_test.go` 的 `facadeFrozen`：模块名 → 方法名 → 签名串），查签名漂移 / 未登记方法 / 段内死条目。模板自带模块的冻结段随模板下发（account 8 条、audit 显式空段）；克隆仓自有模块默认不冻结，需要冻结时在 `internal/archtest/facade_frozen_local_test.go`（升级不触碰的自有文件）的 `init()` 里登记。模板维护仓内所有模板门面须入表、表无残留；`FACADE_STRICT_GUARD=1|0` 可强制开/关严格度，缺省按 git remote 判模板仓。

克隆仓的登记文件全文如此（签名串 = 方法行剥掉行内注释后的原文；给模板自带模块加出口也在这里登记）：

```go
package archtest

func init() {
	freezeFacade("order", map[string]string{
		"OrderBriefs": "OrderBriefs(ctx context.Context, ids ...int64) ([]OrderBrief, error)",
	})
}
```

## 分包与聚合判据

import 白名单管「谁能引用谁」；本节管「新包放哪、哪些包该聚合」——新增包、挪包、
聚合犹豫时按以下判据裁决（速查版见 `.claude/rules/architecture-standard.md`，
编辑结构时自动注入）。

### 1. 分层判据：包位于所有消费者的最低层之下

一个包的目录层级不得高于它的**任何一个**消费者。目录树是依赖图的投影——
读者从树就能读出「谁在下」，不靠逐个翻 import。

> 案例：`internal/store/langstore` 不放 `shared/lang/internal`。lang 持久化被
> shared/lang（跨领域）消费，而 shared 在 internal 之上——store 必须降到
> 消费链最低层（平台层）才能被两边引用。
>
> 案例：审计身份契约放 `shared/audit` 而非任一模块——双向都有消费方（写侧
> account guard 链尾、读侧 audit 采集中间件），单侧持有即成 Go import 环
> （account 根包 import helper 装配 guard、audit 面又需 account facade 取
> guard）。**双向消费的跨模块数据契约归 shared 中立地；单向对外暴露才走
> facade 根包**。领域审计事件沿同一落位：发送方是各业务模块（shared/audit.Emit）、
> 消费方是 audit 模块消费者，topic 名经 shared/events 中立契约包约定——双方只
> 向下依赖本包，互不 import。

### 2. 聚合判据：共享抽象才聚合，共享依赖不聚合

- **聚合的理由是共享抽象/共享机制**：同一机制的多形态（`server/` 五包共享
  「运行形态」抽象）、同一抽象的多实现，才值得聚合进一个子树。
- **仅共享底层依赖不构成聚合理由**：一批包都 import gorm ≠ 该聚合成一个
  大目录。技术分类聚合是 dao god-package 反模式的重演。
- **rule of three**：两处重复容忍，第三处出现才提取共享内核——过早抽象
  比重复更贵。
- **无实体的开放能力可立域，纯机制横切归 shared**：会长出业务/实体/对外
  契约的能力族（有生长预期、URL 模块段要语义诚实、生长路径须 mooth 可达）
  立领域模块（先例 audit、system——平台能力长成域）；永不长实体的纯机制
  横切（探活/翻译/端口前缀谱系）归 shared（先例 health/lang/facepath）。

### 3. 机制层与形态层分立

- **机制**（被消费的通用能力，如 `httpserver` 的 Runner/Setup）独立成包，
  位于消费者的目录之下、平级于消费它们的子树。
- **形态**（`-mode` 的运行形态选项）按形态聚合（`server/` 子树五包与
  `-mode` 五个值一一对应）。
- 两轴不合并：`server/httpserver` 会把机制伪装成第六种形态——机制被
  `server/userport` 消费，同树平级等于目录谎报层级。

### 4. 子树分组触发线

- 根 `internal/` 下出现 ≥2 个同类前缀包即分子树（先例：`failedstore` +
  `langstore` → `internal/store/`）。
- **平台层先行，业务项目按触发线跟进**：使用方第一眼看到的应是最终形态；
- 模块自有持久化放 `modules/<m>/internal`——模块数量增长不推高
  `internal/store` 膨胀（平台 store 只收跨领域真正的平台件）。

### 5. middleware 归属

```
层 1  协议级（引擎全局链）   internal/httpserver/      Setup 按序挂
层 2  模块私有实现           modules/<m>/internal/middleware/
层 3  挂载点组装             模块 faces 挂路由时 group.Use(...)   ← 生效处
（跨仓共享件在 gomooth/pkg/http/middleware，模板不改动）
```

| 新中间件性质 | 落点 |
|---|---|
| 所有端口都要 / 协议相关（trace id、header 解析） | `internal/httpserver/`，入 Setup 链并更新链注释与形状测试 |
| 单领域使用（鉴权、签名，含面专属件） | `modules/<m>/internal/middleware/`（可子目录分面）+ 挂载点 `Use`（配置门控） |
| 端口面级件（整面生效的限流/匿名缓存） | 随端口 setup closure 装配（先于一切面路由注册——gin `Use` 只覆盖后续路由）：零模块依赖的落端口运行器包（`internal/server/openapiport/middleware.go`）；带模块依赖的经 `registry.RegisterPortMiddleware` 注册、端口取挂（先例：公开路由 HTTP 缓存）。模块面壳禁挂面级件（archtest 守护测试强制） |
| 「机制归平台、实现按模块变」 | 挂载点自挂模式（实现归模块、配置门控、面挂载点生效）——不设平台注入位 |
| 跨模块业务横切 | 先问能否做成 facade 只读服务或组合件工厂（鉴权 guard 即此形态，`account.Facade.UserGuard()` 等）；入链的协议性中间件下沉 `internal/httpserver/`，不入链的协议性叶子助手（写头、帧写出之类）下沉家族包 `pkg/http`（先例 `pkg/http/sse`），否则是「模块间只准 facade」的违例信号 |

端口 HTTP 缓存分两条通道，实现都在 `account/internal/middleware`、配置门控 `[server.<port>].cache`：
受保护路由的缓存件挂在鉴权守卫链尾（用户端/管理端 `helper.UserGuard()/AdminGuard()`、开放面
`openapi.Guard()`——请求已过鉴权，身份直接取上下文，命中不跳过鉴权）；公开路由（规则声明
`scope = "public"`）由引擎级的匿名缓存件处理，经 `registry.RegisterPortMiddleware` 注册、
端口 setup closure 取挂（先于 Runner 的 Routes 挂载循环）。安全闸：守卫链首环写入「受保护路由」
标记，引擎级匿名缓存件按处理链是否含标记环跳过受保护路由——误配的公开规则对受保护路由不生效。
开放面限流为零模块依赖形态：实现在 `internal/server/openapiport/middleware.go`、随端口 setupEngine
装配（Redis 未启用降级直通）；签名/鉴权件仍属 account（域 router 挂载，跨模块经 facade 出口——
域内聚布局见 modules/account 模块 README）。

守卫链相关另有两个非中间件的 registry 契约位，均为「注入即接管、卸载自动回退」：
`RegisterAdminRoleHook` 管理端默认角色钩子（角色模块 Register 相位注入，`IsSuper` 必填、
其余三函数可选，单值注入后登记覆盖——account 的自动建号/超管判定未登记时走出厂默认）；
`RegisterSelfServiceRoute` 本人自助路由登记（登出、改密等，按端口 + method + 路由模板
精确登记，供授权模块的角色校验件精确放行）。

守卫链的 RESTFul 段另有内容协商豁免：流式/下载/浏览器直连端点在路由挂载闭包期
（面壳 Register 内，与路由注册同一表达式拼前缀——`facepath.Prefix` 依赖配置解析后
的隔离模式）`registry.RegisterRESTFulIgnore` 登记（端口 + method + 路由模板），先例：
audit 领域审计导出端点，account 守卫链的 `RestfulGuard` 请求期读表放行，未登记端点
照常内容协商拦截。登记落点两态：面壳（audit 导出——域 router 收 `gin.IRouter` 拿不到
前缀）与域 router 自身（OIDC 回调——`adminapi/oidc/router.go` 前缀一次求值在手，
登记随 `[modules.account.oidc].enabled` 门控与路由同生灭，关闭态零登记）。

otel 依赖分层约束：SDK 与 exporter 只进 `internal/telemetry`（SDK 装配是平台级机制；守护测试：`TestOTelSDKOnlyInTelemetry`），
其余包按约定至多引 API 层——`go.opentelemetry.io/otel`、`otel/trace`、`otel/log`、`otel/metric`。

## 启动流程

```
cmd/server/main.go → modules.RegisterAll()   # fwmod.IModule 切片循环：Register 登记面/任务/命令/消费者/钩子/迁移 + Release 挂链
  → bootstrap.Boot(cnf)
    → initialize：ParseConfig → InitLogger → 配置告警输出（进应用日志）→ InitDataBase（DB→Locker→Redis→Cache）
    → registerPlatformMigrations（平台 store 表）→ MigrateData（具名迁移 Migrator → 基线闭包于锁下）
    → registry.BootHooks()（管理员种子等）
    → app.Manager 注册运行器（-mode 决定：all=user+admin+openapi+cron+consumer）
    → apps.Run(ctx)（信号 → 逆序 Shutdown）
    → mqhelper.ShutdownProducer（消息生产者：晚于一切在途工作）
    → global.Release（LIFO：模块释放钩子 + redis→locker→db，cache 并入 redis CloseAll）
```

启动链中信号触发与逆序 Shutdown 的运行形态语义（未守护）；`global.Release` 的幂等与 LIFO 顺序（守护测试：`TestRelease_Idempotent`、`TestRelease_LIFOOrder`、`TestRegisterRelease_AfterReleasePanics`）。

**迁移所有权（分布式）**：表的所有者声明自己的 AutoMigrate——模块在
`modules/<m>/migrate.go` 经 `registry.RegisterMigration` 登记（操作模型即 DDL
权威，无迁移侧副本）；平台 store（failedstore/langstore）由 bootstrap 统一
登记。`global.MigrateData` 在 `auto_migrate` 门控下按注册顺序统一执行。
两轨并存——一次性 DDL / 数据回填 / 门控建表另走具名版本化迁移
（`registry.RegisterMigrationVersioned`，先于基线闭包执行），机制见
`docs/deployment.md`「版本化迁移」。
迁移经 `database.AutoMigrateWithComment` 走统一入口：MySQL 表注释与时间列补丁、
PostgreSQL 表注释 + `updated_at` 触发器 + 自增序列对齐、sqlite 跳注释与补丁、
**禁建外键**（has-many 关联不落 FK 约束，仅存 id 软引用）、
索引一律 gorm 自动命名（sqlite 索引名为库级全局、PostgreSQL 为 schema 级全局，显式命名跨表撞名）（守护测试：`TestAccountMigrationRegisteredAndRunnable`、`TestMigrationRegistration`、`TestPlatformMigrateTablesConstant`、`TestAutoMigrateAddsOnUpdateForMySQL`、`TestAutoMigrateOnUpdateSqliteNoop`、`TestAutoMigrateSkipsForeignKey`、`TestAutoMigratePostgreSQLTableAndComments`、`TestAutoMigratePostgreSQLUpdatedAtTrigger`、`TestAutoMigratePostgreSQLAlignsSequence`、`TestModuleManifestMatchesTree`）。

cmd 模式：`bootstrap.Command` → `registry.CommandByName` → 执行（cmd.timeout 可包裹超时）→ 关闭消息生产者 → `global.Release`（未守护）。

## 模块解剖与扩展点

- **新增模块**：`mooth new-module <name> --faces user,admin,job`（独立仓 gomooth/mooth）；
  生成整棵子树 + 重生成 `modules/modules.go` 清单——不改任何手写文件（未守护——mooth 仓域行为）。
- **新增面**：`mooth add-face <module> --face <f>`（未守护——mooth 仓域行为）。
- **ecode 号段**：通用语义码在 `shared/ecode`（族平台 10 段 10000-10999，如 100xx/101xx）；模块码五位制
  11001–99999（模块序号×1000，模序 11-99，如 account 11xxx、example 14xxx），声明在各模块 README 首行；
  新模块由 mooth 扫描自最低空段递增（当前下一空段 15）（守护测试：`TestEcodeSegmentSynthetic`、`TestModuleEcodeSegmentConsistency`、`TestScanCodeCountsDetectsDuplicate`、`TestSystemReadmeDeclaresEcodeSegment`）。
- **会话隔离**：[server.user].session.db（默认 10）与 [server.admin].session.db（默认 11）——
  同一用户两端登录互不顶号、注销不连坐（守护测试：`TestSessionStorePortIsolation`、`TestServerPortSplit`）。
- **account 内置可选域（OIDC）**：配置门控范本——`[modules.account.oidc].enabled` 启动态门控，路由与回调豁免随门控挂载、关闭态不登记，两张表仍随基线闭包建立（与 audit 整模块级 enabled 不建表不同）；`[modules.<name>]` 声明式结构体首例（守护测试：`TestAdminAPIRoutesOIDCGateOff`、`TestOIDCEnabledReadsDeclaredConfig`、`TestOIDCModuleConfigWiredViaRegister`）。

## 全局组件访问

| 组件 | 访问方式 | 禁用时行为 |
|------|---------|-----------|
| 配置 | `global.Config()`（原子读） | —（守护测试：`TestSwapAtomicity`、`TestConcurrentSwapAndRead`） |
| 日志 | `global.Log`（`*slog.Logger`） | — |
| 环境 | `global.Env()` | — |
| 数据库 | `global.Database().Get("platform")` | 返回未注册错误（守护测试：`TestGetUnknownName`） |
| Redis | `global.Redis().Get(<连接名>)`（连接管理器按名取用：`RedisDefault` 主连接 / `RedisSessionUser`·`RedisSessionAdmin` 两端会话 / `RedisCache` 缓存存储，模块具名连接随 `[[data.redis.connects]]` 注册） | Get 返回 not found（守护测试：`TestRedisManagerDisabled`） |
| 分布式锁 | `global.Locker()` | 返回 error（守护测试：`TestAccessorsDisabledReturnError`） |
| 缓存 | `global.StringCacheManager()` | 返回 error（守护测试：`TestAccessorsDisabledReturnError`） |
| 释放钩子 | `global.RegisterRelease(fn)` / `global.Release(ctx)`（幂等，LIFO） | Release 后注册 panic（守护测试：`TestRelease_Idempotent`、`TestRelease_LIFOOrder`、`TestRegisterRelease_AfterReleasePanics`） |

## 事务经 ctx 携带

跨多次 DAO 写入的原子化不走「dao 层各自 Transaction」拼装，而是 `database.WithTx` 开事务、
ctx 向下携带、DAO 认领（`internal/database/tx.go`）：

- **service 层**：`database.WithTx(ctx, "<连接名>", fn)`——ctx 已带**同名**事务则直接加入（嵌套
  不重开，内层错误沿 gorm 返回路径让外层一起回滚）；否则按连接名开新事务，把事务与连接名放进
  传给 fn 的 ctx。连接不可达时报错、fn 不执行。
- **DAO 层**：各 dao 包私有 `conn(ctx)` 认领（模式见 `.claude/rules/repository-standard.md`
  「事务」节）——`TxFromContext` 无事务走连接池；**异名报配置错误**而非静默落连接池（那会把写入
  漏到事务外）；同名返回事务。
- **事务与连接名成对存放**：不同模块配置了不同 `db_connect` 时取不到（或报错），不会误加入
  别人的事务把写入落到事务外。
- **facade 只读契约不变**：机制允许同一连接名下的模块共事务，但跨模块写仍不是模板开的口子——
  需要跨模块共事务的业务应落同一模块内（守护测试：`TestWithTx_RollsBackAllWrites`、`TestWithTx_NestedJoinsSameName`、`TestWithTx_UnknownConnectionDoesNotRunFn`）。
