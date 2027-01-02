# Changelog

本模块变更记录，随模块分发；格式沿模板仓：未发布节收新条目，发布时转正式版本节（## <版本>（YYYY-MM-DD））。

## 未发布

## 0.2.7（2027-01-02）

### 变更

- DAO 构造与连接不可达守卫对齐模板仓标准模式：11 个 `New*()` 取连接 / 建 DAO / 建 Searcher 失败时返回零值 DAO（此前以 `_` 吞掉错误、字段潜伏 nil），各导出方法首行按所用字段判空，连接不可达时报带模块名的错误（`rbac dao.<名>: database connection <连接名> unavailable`）而非 nil deref panic；facade 与迁移入口本就显式判错，形态不变。配置的连接名未注册或未就绪时，服务层收到的是可诊断的错误而非进程崩溃
- 角色名唯一索引冲突的兜底判定改走 `framework/dberror.IsDuplicateEntry`（驱动错误类型判定），替代按错误文案匹配三方言关键字的本地实现——驱动升级改文案不失配、正文恰含同串数字不误判；服务层转出的业务码（`RoleTitleExists`）不变

## 0.2.6（2026-12-31）

### 新增

- 权限点同步支持宿主路由过滤：`rbac.RegisterRouteFilter(r)` 登记过滤器（形态 `func(method, path string) bool`，path 为注册形态路由、返回 true = 排除；可多个，任一命中即排除；单次同步可用 `core.WithRouteFilter` 覆盖）。被过滤的 (method, path) 不入权限点——同步跳过建行；存量行退役（不分启停）：按既有重复收敛的口径先清角色绑定与用户直授（软删）、解引用页面入口引用（`menus.permission_id` 置 0），再软删行，统计 `retired`/`retired_bindings` 进 `SyncStats` 与同步汇总日志；幂等重跑不重复。用途：业务专属的、根本不该出现在授权树的路由（平台探活、自助路由与 account 匿名面已由内置缺省过滤覆盖，见「变更」）。宿主层未登记时不做宿主匹配

### 变更

- 权限点同步加内置缺省过滤（恒生效、不可关闭；与宿主 `rbac.RegisterRouteFilter` 登记位叠加，宿主只需登记业务专属的排除）：① 平台探活与静态资源——`/endpoint`、`/healthz`、`/readyz`、`/storage/*filepath`、`/ping` 与各模块 `<module>/ping`；② 本人自助路由登记项——`registry.RegisterSelfServiceRoute` 的管理端登记（登出、改密、OIDC 我的绑定等，零配置，随登记自动生效）；③ account 匿名面——`/account/auth/*`、OIDC 回调 / 身份源摘要 / 发起授权，与本模块本人 profile（`/rbac/profile`）。判定按剥离端口段后的路径（目录 / 域名隔离两形态同义）。命中路由跳过建行并纳入存量退役候选，处置口径同宿主过滤（清角色绑定与用户直授、解引用页面入口、软删，幂等）。**升级影响**：0.2.5 → 0.2.6 首次同步会退役既有库里的探活 / 匿名 / 自助权限行——预期清理，重跑零重复；宿主过滤表中与内置重叠的条目可移除。已下线路由的存量行不受影响（「路由消失不删」语义不变）

### 修复

- 权限点归属菜单补解析不再路由驱动：此前数据源按当前路由表取点集，端点被新接口取代（如角色授权合并接口下线的 `/roles/:id/permissions`、`/menus/:id/role-menus`）后路由行从路由表移除而权限点行保留，这类存量行永远进不了补解析候选、授权树里恒挂「未归属」；现改取全部「归属未解析」的 API 行按路径解析——已下线路由的存量行同样回填（页面入口点与已钉值绝不动、解析不到保持原值的既有规则不变）。归属只供展示分组，误归不产生授权后果
- 权限点归属菜单补解析覆盖悬空归属：候选从「menu_id IS NULL」扩为「NULL 或指向已软删/不存在菜单」——页面改造删旧页建新页后旧顶级菜单软删，指向它的权限点行（如集群域 8 行）既不是 NULL 也不在补解析候选里，授权树里照旧挂在已删菜单下（呈现为「未归属」根）；现重解析到现行菜单（如 `/clusters` → `/settings/clusters`）。页面入口点的悬空旧指针随页面修正（改指现行引用它的活菜单，不走前缀解析）——入口点的 NULL 归属是设计态（建线前同步）仍不回填。已钉未归属（0）与指向活菜单的行绝不改写；解析不到保持原值不动——悬空行不改成 NULL，解析成功才改写

## 0.2.5（2026-12-23）

### 新增

- 存量库菜单补种命令 `rbac:backfill-menus`（`-mode=cmd`）：菜单基线只在菜单表为空时一次性建线，存量库后续版本新增页面的菜单行不会自动长出、预置角色的菜单绑定随之缺位；本命令按登记种子的菜单树逐节点补种缺失行并补齐预置角色的菜单绑定。只加不删、幂等可重跑：按 path 含软删查、存在即跳过（不复活被删菜单、不覆盖管理员改名/调序/隐藏）；软删父下的缺行子不补；空 path 节点（按钮级）不补；软删绑定 = 管理员显式解绑，不回填；角色不存在（含软删）静默跳过。内嵌与 `rbac:sync-permissions` 同源的权限点增量同步（补建页面的入口权限点本轮即解析落值），权限点归属补解析随跑，末尾权限集缓存全失效。与默认数据种子共用种子互斥锁（被他持本轮跳过、重跑即完成），同步锁被他持报占用。出口汇总日志 `rbac: menus backfilled summary`（`created`/`roles`/`granted`，空转同样留痕）+ 逐角色明细；与 `rbac:sync-permissions` / `rbac:grant-preset-permissions` 各补存量库升级缺口的一段，互不依赖、可任意顺序重跑

### 修复

- golangci-lint 门禁清零（模板 v0.5.9 基线起 lint 纳入 pre-commit / CI 门禁）：方言名改 `db.Name()` 直取（去掉对嵌入字段 `Dialector` 的冗余选择符，三处）、角色数据范围的 `switch` 改标签化、删除 departments 包未被调用的 `uniqueIDs` 拷贝（正本在 dao 包）

### 测试

- 补种用例数据面清理收窄：权限点行按内嵌同步前的 id 基线删除，不再按路径宽匹配——其他来源、其他用例的权限点行不受波及（与补授用例同口径）
- 补种命令闭包冒烟轮：真实装配（`Module.Register`）经 `registry.CommandByName` 取命令闭包执行，断言两段运维契约日志键（`rbac: menus backfilled summary` 与逐角色 `rbac: preset menu bindings granted`）经闭包照常输出——实现体直跑覆盖不到闭包的折算与明细段

### 变更

- **模板基线同步 v0.5.10：sqlite 方言换纯 Go**（framework v0.5.6，modernc.org/sqlite v1.64.0）：全链路不再依赖 CGO——`CGO_ENABLED=0` 全量测试通过，`make build:linux` 产物 sqlite 开箱可用，Dockerfile 不再装 gcc。约束错误消息文本形态变为 `constraint failed: UNIQUE constraint failed: <表列> (2067)`，按完整文本断言的调用方注意。**glebarez 冲突注意**：项目依赖图若含 `github.com/glebarez/sqlite`（gorm 纯 Go 驱动，注册名同为 `sqlite`），与本方言同进程启动即 init panic——升级时移除该依赖或统一改走本方言。v0.5.10 另接入 framework v0.5.6（sqlite 重建表撞依赖视图修复，附迁移幂等守护用例）与 testhelper PostgreSQL 档两处用例修，对模块无行为影响

## 0.2.4（2026-12-19）

### 新增

- 预置角色权限补授命令 `rbac:grant-preset-permissions`（`-mode=cmd`）：存量库升级后为预置角色补授新路由的权限点绑定——种子对已存在的角色整体跳过（一次性种子语义），绑定不随权限点登记回填，本命令补上这一段。按登记种子清单汇总各预置角色的权限引用（跨种子同名合并；super 保留名不进清单），只加不删、幂等可重跑：已有绑定不重复，清单外既有绑定与管理员手工收回的绑定（软删）一律不动（不复活软删）；角色不存在（含软删）静默跳过、不建角色；内嵌与 `rbac:sync-permissions` 同源的权限点增量同步，全程持同步互斥锁（被他持报占用）；末尾权限集缓存全失效，补授即时生效
- 补授命令执行汇总日志：`GrantPresetPermissions` 出口统一打一行汇总（`roles`/`added` 汇总口径，形态同 `rbac:sync-permissions` 的执行日志）——无种子或绑定已全补齐（零新增）的空转出口同样留痕，运维据此确认命令确实执行过；逐角色明细日志不变

### 修复

- 管理面请求与响应契约生成标签缺失：嵌入结构体未标 `tstype:"-,extends"` 时 tygo 生成的 TS 契约丢弃嵌入字段，查询过滤参数只有 `form` 无 `json` 标签生成 TS 丢列；menus/permissions/roles 的请求与响应结构体补齐标签，前端契约不再失真
- departments 契约同类缺陷顺手补齐：`ModifyRequest`/`TreeRequest` 的嵌入结构体同样补 `tstype:"-,extends"`

### 测试

- 补授命令占用分支端到端用例：真实装配（`Module.Register`）+ 占用态锁桩，断言命令闭包把同步占用错误折算为 `ecode.SyncOccupied` 业务码上抛（端到端走通登记命令闭包）
- 补授用例数据面清理收窄：权限点行按内嵌同步前的 id 基线删除，不再按路径宽匹配——其他来源、其他用例的权限点行不受波及；`permVerOf` 帮助函数注释如实描述（版本键由清理里的缓存失效先行种入，缺失键读取会报错而非视为 0）

### 文档

- README 端点总览补一句补授命令走法与幂等口径：`rbac:grant-preset-permissions` 补授失败（如并发撞唯一索引）重跑即愈，命令幂等

## 0.2.3（2026-12-18）

### 新增

- `rbac.ResetDefaultDataForTest()`：清空宿主登记的默认数据三槽（种子、标题解析器、菜单解析器）。此前 `RegisterDefaultSeed` / `RegisterTitleResolver` 为追加型且无复位入口，宿主测试包逐用例重登记会累积 N 份

### 修复

- `[modules.rbac] default_role` 配置了但角色不存在或已停用时，建号兜底静默折叠为不授予、无任何日志；现各记一条 `WarnContext`（点名配置键与角色名），行为不变仍不授予。下游文档若按旧行为写「静默不授」，改为「告警不授」

### 文档

- README 扩展点补两句：页面入口权限点不由补解析回填（首启建线前同步的入口点 `menu_id` 为 NULL）；宿主查询面做成启动态门控须先开门再首启——门控关闭态首启会记「未解析」告警，且该面入口归属与预置角色绑定就此缺失（种子与绑定一次性，不随门控打开回补，需手工授权补齐）

## 0.2.2（2026-12-17）

### 新增

- 跨模块只读出口 `Facade.UsersWithPermission(ctx, method, path)`：按权限点反查持有用户 id——精确 (method, path) 双形态定位启用 API 权限点（path 为权限点注册形态字面量，不展开参数段与通配尾缀；软删行、停用点、非 API 类型行不参与），取「启用角色路径 ∪ 账号直授」两路持有者并集，去重升序；super 不经权限点绑定放权，不在结果里；无点命中返回空集（非 nil）
- `RoleSeed.Menus`：预置角色的菜单绑定引用集（菜单前端路由 path，如 `/apps`）。`SeedDefaults` 建角色时按 path 解析写 `role_menus`（菜单建线之后一次全量读建索引，本轮建出的行即刻可解析；停用菜单可绑定，由用户菜单树的停用剪枝隐藏），缺行引用告警跳过不阻断，与权限点绑定、角色行同事务同生同滚。此前预置角色只绑权限点，非 super 用户登录后菜单为空

### 修复

- 默认数据种子扩展点宿主实际不可实现：`DefaultSeed` 两方法返回的 `model.MenuSeed`/`model.RoleSeed` 与字段枚举 `attr.MenuType`/`attr.DataScope` 属模块私有（`internal`），根包无别名，`modules/rbac` 之外的包写不出种子。根包补导出：`MenuSeed`/`RoleSeed`/`MenuType`/`DataScope` 类型别名，菜单类型常量 `MenuTypeDirectory`/`MenuTypePage`/`MenuTypeButton`，数据范围常量 `DataScopeAll`/`DataScopeSelfDept`/`DataScopeSelfDeptAndChildren`/`DataScopeCustom`（`DefaultSeed` 接口签名不变）

## 0.2.1（2026-12-17）

### 变更

- 移除 dao 层无生产调用的三个持有集读取方法（`IsSuper`/`RolesOfUserHeld`/`PermissionIDsOfUserHeld`，仅测试双路对拍使用；模块内部包，不影响对外接口）

### 修复

- 权限守卫测试输出零告警（设计性告警路径改为捕获断言）

## 0.2.0（2026-12-17）

### 破坏性变更

- 下线 `GET/PUT /roles/:id/permissions` 与 `GET/PUT /menus/:id/role-menus`：角色授权由合并接口 `GET/PUT /roles/:id/authorization` 取代（菜单绑定与权限点绑定一次读写）；已下线路由的既有权限点行保留（同步只增改不删行），建议在管理面停用
- 合并授权接口对 super 保留角色恒 403（`RoleSuperProtected`）：super 不经授权面改动，持有人增减走用户角色换绑
- 非 super 的角色/权限管理员受授予范围约束：新增授予须 ⊆ 操作者自身持有集（101023–101026，收回不受限）；边界读失败一律从严——目标是否 super 读失败按「持 super」论、操作者读失败按「非 super」论、持有集读失败按空集论
- 合并授权强制页面入口权限点随页面一并授权（101029）
- 权限点编辑对名称与启停为全量替换语义（`ModifyPermissionRequest`）
- 菜单删除目标不存在改为返回不存在（原静默成功）
- HTTP 状态码对齐：校验/值域类 500→400；资源不存在类 101002/101003/101008/101011 由 500、101018 由 400 统一为 404；101016 由 500 改 409（并发状态冲突非输入错误；内部错误保持 500）

### 新增

- 合并授权接口 `GET/PUT /roles/:id/authorization`：单事务双写菜单与权限点绑定
- 账号直授权限 `GET/PUT /roles/users/:userID/permissions`（新表 `rbac_user_permissions`）：授权查询为角色路径 ∪ 直授，授予同样受范围守卫；用户级授权属 NIST RBAC Core 之外的自定义扩展，建议仅用于个别账号的例外放行
- 权限点归属菜单：`Permission.MenuID` 三态（NULL=未解析 / 0=钉为未归属 / >0=归属）；宿主经 `RegisterMenuResolver` 注入解析器，管理端启动补解析存量行；页面入口权限点归属随页面锁定（101032）
- 权限点管理：`POST /permissions/sync` 路由扫描同步（互斥，同时仅一个同步在跑）、`PUT /permissions/:id` 名称与启停编辑、可注入标题解析器（出厂形态标题回填，手改不覆盖）、列表单页上限 500
- 菜单治理：`includeDisabled` 查询含停用全树（节点带 `State`）、用户菜单祖先回溯补齐目录链与停用子树剪枝、移动防成环（101027）、有子菜单不可删（101028）、新建校验挂载父节点存在且未软删（101008）
- 批量用户角色查询 `GET /roles/users?userIds=`（≤200 个）
- 默认角色钩子（平台 `AdminRoleHook`）：`IsSuper`/`CheckDefaultRole`/`BindRole`/`FallbackDefaultRoleID`；兜底角色解析到 super 保留名时拒绝并告警（super 永不经自动建号发放）
- 默认数据种子：宿主经 `RegisterDefaultSeed` 登记，管理端启动 `SeedDefaults` 消费（菜单基线聚合后首次启动一次落库，角色按名幂等）；配置 `[modules.rbac] default_role` 指定自动建号的兜底角色
- 权限校验对本人自助路由放行：内置 profile 加平台 `registry.RegisterSelfServiceRoute` 登记位（精确匹配路由模板，身份校验仍先行）——零权限用户亦可达自身账号页
- 角色/菜单/权限点 11 条写路径发出领域审计事件（经 `shared/audit` 契约，宿主装审计模块即落库）
- 响应契约类型导出：`RoleEntity`/`RoleBrief`/`PermBrief`/`MenuEntity`/`PermissionEntity`（service 响应包）与 `ProfilePayload`（面层聚合）——均属模块内部组合件，宿主可导入的仅 `facade.go` 的 `RoleBrief` 与 `ScopeBrief`

### 修复

- 非 super 分配 super 角色、自绑高权角色的提权路径
- 零权限用户无法访问 profile
- 三级菜单树丢孙节点
- PostgreSQL 唯一约束冲突未识别（`dao.IsUniqueViolation` 覆盖四种错误形态；SQLSTATE 按标注精确匹配，正文恰好含 23505 的其他错误不误判）
- PostgreSQL 主部门查询布尔字面量（`is_primary = TRUE`）
- 权限点唯一索引改名 `idx_api_point` → `idx_permissions_method_path`（迁移自动删旧索引）
- `RolesOfUser` 固定 `roles.id` 升序（结果稳定可复现）
- departments 控制器统一使用 `ctx.Request.Context()`

## 0.1.0（2026-12-12）

- 测试守卫与登录闸断言适配守卫注入位的复数登记形态（平台守卫登记支持
  多次追加，rbac 按新形态登记）
- 基线同步推进至模板平台当前主线
- 菜单与部门创建后失效权限集缓存（新增即生效）
- 多角色用户的数据范围按各角色解析结果取并集
- 权限点同步：读错误中止不再吞错新建；入口加互斥（同时只允许一个同步
  在跑）；存量重复权限点收敛为单行并迁移角色绑定
- 补齐六处请求校验：菜单类型值域、权限点详情与列表参数、用户换绑的目
  标用户存在性、多主部门拒绝、停用子部门拒绝删除
- 新增 HTTP 层测试基建（守卫与登录闸用例在此固化）
- super 保留角色接口守卫与启动自动纠正（见上节）
- 管理端登录闸语义见「登录闸」一节

