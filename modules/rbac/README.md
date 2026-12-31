# rbac 模块

ecode: 101xxx

角色/菜单/部门/数据权限/权限点领域模块（管理端成品）。安装后管理端登录
由「持任一启用角色」把关，接口访问按角色授权的菜单与权限点判定。

## 面

- adminapi（管理端；路由前缀 `/admin/rbac`）

### 端点总览

| 端点 | 说明 |
| --- | --- |
| `GET/POST /roles`、`GET/PUT/DELETE /roles/:id` | 角色分页/新建/详情/修改/删除 |
| `PUT /roles/:id/scope` | 角色数据权限范围设置 |
| `GET/PUT /roles/:id/authorization` | 角色授权合并读写：菜单绑定 + 权限点绑定一次取回、单事务双写（取代下线的两对分配端点） |
| `GET/PUT /roles/users/:userID` | 用户角色换绑读写 |
| `GET /roles/users?userIds=` | 批量用户角色查询（≤200 个） |
| `GET/PUT /roles/users/:userID/permissions` | 账号直授权限读写：与角色授权取并集构成用户实际权限 |
| `GET /profile` | 当前登录者 profile（角色/权限点/菜单树聚合；前端路由判定数据源） |
| `GET/POST /menus`、`GET/PUT/DELETE /menus/:id` | 菜单全树/新建/详情/修改/删除（`includeDisabled=true` 含停用全树） |
| `GET/POST /departments`、`GET/PUT/DELETE /departments/:id` | 部门树/新建/详情/修改/删除 |
| `GET/PUT /departments/users/:userID` | 用户部门绑定读写（主部门至多一个） |
| `GET /permissions` | 权限点分页（单页上限 500） |
| `GET /permissions/:id` | 权限点详情 |
| `POST /permissions/sync` | 路由扫描同步权限点（互斥，同时仅一个同步在跑；亦可走命令 `-mode=cmd -cmd.name=rbac:sync-permissions`） |
| `PUT /permissions/:id` | 权限点编辑：名称与启停（全量替换）+ 归属菜单三态 |

存量库升级后预置角色的权限补授走命令 `-mode=cmd -cmd.name=rbac:grant-preset-permissions`
（按登记种子清单只补缺失绑定，只加不删；内嵌与 `POST /permissions/sync` 同源的
互斥同步）。补授失败（如并发撞唯一索引）重跑即愈，命令幂等。

一次性命令：`-mode=cmd -cmd.name=rbac:backfill-menus`——菜单基线只在菜单表为空时
一次性建线，存量库后续版本新增页面的菜单行不会自动长出；本命令按宿主登记种子的
菜单树逐节点补种缺失行（按 path 含软删查，存在即跳过）并补齐预置角色的菜单绑定
（内嵌权限点增量同步；只加不删、可重复执行，管理员删除的菜单与解绑的绑定不被回填；
与默认数据种子共用种子互斥锁，被他持本轮跳过）。执行出口打一行汇总日志（空转同样留痕）。

已下线：`GET/PUT /roles/:id/permissions` 与 `GET/PUT /menus/:id/role-menus`
（由 `GET/PUT /roles/:id/authorization` 取代）。权限点同步不删已下线路由的
既有权限点行，建议在管理面停用。

菜单治理约定：移动到自身或子菜单下拒绝（防成环）；有子菜单先删子再删；
用户菜单树按启用全集回溯补齐目录祖先、停用目录剪除子树。

## 配置（[modules.rbac]）

| 键 | 缺省 | 说明 |
| --- | --- | --- |
| `db_connect` | `platform` | 模块使用的数据库连接名 |
| `heal_super_role` | `true` | super 角色启动纠正开关（见下节） |
| `super_user_id` | `1` | super 入口账号（须在账号模块持有 super 角色才参与绑定） |
| `default_role` | （空） | 自动建号的兜底角色名（须为存在且启用的角色；配置了但不存在或已停用时告警且不授予；配置为保留名 super 时拒绝并告警；未配置则建号不绑角色） |

## 扩展点

宿主（或其它模块）在装配期登记，模块启动/运行期消费：

- `rbac.RegisterDefaultSeed(s)`：登记默认数据种子（`DefaultSeed` 两方法
  `MenuTree()` 菜单树基线与 `RoleSeeds()` 预置角色；数据属宿主、模块不内置）。
  种子类型与枚举以根包形态导出，宿主只 import 根包即可构造：`MenuSeed`/
  `RoleSeed`（及 `MenuType`/`DataScope`）类型别名，菜单类型常量
  `MenuTypeDirectory`（目录）/`MenuTypePage`（菜单）/`MenuTypeButton`（按钮），
  数据范围常量 `DataScopeAll`/`DataScopeSelfDept`/`DataScopeSelfDeptAndChildren`/
  `DataScopeCustom`。管理端启动钩子消费：菜单基线仅在菜单表为空时一次性落库，
  角色按名幂等（同名含软删已存在即跳过、绑定不重置）。`RoleSeed.Permissions`
  为权限点引用集（`"METHOD /path"`），`RoleSeed.Menus` 为菜单前端路由 path
  引用集（如 `/apps`）——建角色时按 path 解析写 `role_menus`（非 super 用户的
  profile 菜单树由其驱动，无绑定的预置角色登录后菜单为空）。缺行引用告警跳过
  不阻断，绑定与角色行同事务同生同滚。绑定的页面菜单若带入口权限点，该权限点
  须在同种子 `Permissions` 内——与管理端授权接口的不变量一致（页面入口权限点
  随页面一并授权，101029）；种子层不校验，缺失时用户看得到菜单、进入即 403。
  宿主把某个查询面做成启动态门控时须先开门再首启：门控关闭状态下首启，种子
  引用的该面入口权限点尚未同步，会记「未解析」告警且该面入口归属与预置角色
  绑定被跳过——种子与绑定一次性，门控打开后的下次启动只补权限点行（告警
  消失），缺失的归属与绑定不会回补，需手工授权补齐。
- `rbac.RegisterTitleResolver(r)`：权限点标题解析器，形态
  `func(method, path string) (title string, ok bool)`（path 为注册形态路由）。
  标题表属宿主；同步时出厂形态标题会被解析器刷新，手改过的标题不覆盖。
- `rbac.RegisterRouteFilter(r)`：权限点路由过滤器，形态
  `func(method, path string) bool`（path 为注册形态路由，返回 true = 排除；
  可多个，任一命中即排除；单次同步可用 `core.WithRouteFilter` 覆盖）。
  内置缺省过滤已覆盖平台探活与静态资源（`/endpoint`、`/healthz`、`/readyz`、
  `/storage/*filepath`、`/ping` 与各模块 `<module>/ping`）、本人自助路由登记项
  （`registry.RegisterSelfServiceRoute` 的管理端登记）与 account 匿名面、本模块
  profile——恒生效、不可关闭；宿主登记位留给业务专属的排除（如本人自助但不走
  登记位的站内收件箱）。被排除路由不入权限点（同步跳过建行）；存量行退役——清
  角色绑定与用户直授（软删）、解引用页面入口（`menus.permission_id` 置 0）、
  软删行（统计 `retired`），幂等重跑不重复。
- `rbac.RegisterMenuResolver(r)`：权限点归属菜单解析器，形态为
  「权限点路由 path → 菜单 path」：宿主收到权限点的 API path（剥离端口段），
  返回其归属菜单 path 与是否命中（最长前缀命中由注入方自行实现）；
  path→id 由模块自解——补解析按一次菜单全量读建 path 索引。登记后管理端
  每次启动补解析「归属未解析」的存量行：NULL（含路由已下线的存量行——端点
  被新接口取代后权限点行保留，须归属）与悬空（指向已软删菜单的旧归属——
  页面改造删旧页建新页后失效，重解析到现行菜单）；解析命中但菜单 path 无对应
  行时记告警、该行保持原值不动；归属只供展示分组，解析缺失不报错；未登记时
  补解析钩子零开销。首启时若宿主的菜单行尚未落库，会记下这类「菜单行缺失」
  告警——宿主菜单种子落地后的下次启动自愈（未解析行保持 NULL，每次启动
  重试），无需处理。页面入口权限点（`menus.permission_id` 引用的点）归属随
  页面、不由补解析按路径回填（首启建线前同步的入口点 `permissions.menu_id`
  为 NULL，后启同步的入口点可被解析器即时归属）——按 NULL 行数排查归属缺失
  时勿计入；已钉未归属（0）与指向活菜单的值绝不改写。入口点中现行**无任何
  活菜单引用**的孤儿（旧页软删后未把入口挂回新页）不随页面、走前缀解析归组
  ——编辑面的入口锁只对现行被引用的入口点生效，孤儿与普通权限点同权。
  同一入口权限点被多个活菜单引用（异常种子态）时改指最小 id 菜单并告警。
- `core.WithMenuResolver(r)`：单次权限点同步的解析器覆盖（不传取登记值）。
  `core.ResolvePermissionMenus(ctx)` 为补解析钩子本体，仅在宿主已登记解析器
  时由启动钩子调用。
- `rbac.ResetDefaultDataForTest()`：清空上述三类登记位（测试专用）。宿主测试
  包若逐用例重新 `RegisterAll`，须在每例前调用，或在 `TestMain` 包级一次
  登记——否则种子与标题解析器按登记序累积。
- `registry.RegisterSelfServiceRoute(port, method, fullPath)`：本人自助路由
  登记（fullPath 为含端口前缀的完整路由模板，精确匹配；登出、改密等本人
  操作——account 模块已自登记登出与改密两条）。权限校验件按端口 + method +
  路由模板精确匹配放行本人，身份校验仍先行。

## super 保留角色

角色标题 `super` 为保留名：接口层拒绝删除/停用/改标题/新建同名（改备注
照常）；用户换绑后系统必须仍有至少一个有效 super 持有人。多个管理员同时
换绑时，守卫以各自请求时点的持有人情况判定，高频并发场景建议串行操作。
合并授权接口对 super 角色恒 403：super 的全权语义不经授权面改动，持有人
增减只走用户角色换绑。

授予范围约束（super 豁免；仅约束新增，收回不受限；读失败一律从严——
目标是否 super 读失败按「持 super」论、操作者读失败按「非 super」论、
持有集读失败按空集论）：

| 面 | 操作 | 非 super 操作者的上界 | 拒绝码 |
| --- | --- | --- | --- |
| 用户角色换绑（UA） | `PUT /roles/users/:userID` | 新增角色 ⊆ 自身持有的启用角色 | 101023/101024/101026 |
| 角色授权（PA） | `PUT /roles/:id/authorization` | 新增权限点 ⊆ 自身持有集；页面入口权限点须随页面一并授权 | 101025/101029 |
| 账号直授（UP） | `PUT /roles/users/:userID/permissions` | 新增权限点 ⊆ 自身持有集 | 101024/101025 |

操作者的持有集 = 角色权限 ∪ 账号直授：经直授获得的权限点，非 super 操作者
同样可以经角色授权（PA）或账号直授（UP）再授予他人。

启动时自动保障 super 可用：super 行被软删则复活、被停用则纠正回启用态、
入口账号绑定缺失则重建（先在账号模块确认该账号持有 super 角色）。发生过
纠正即失效权限缓存。`heal_super_role = false` 时只检查告警不修复；super
完全不存在时新建并绑定不受该开关控制（首次启动必须能出 super）。

临时停用 super 只能在数据库里直接做（`UPDATE roles SET state = 0 WHERE
title = 'super'`）；开关打开时，下次启动会被纠正回启用状态。

## 登录闸

安装 rbac 后，管理端登录由「持任一启用角色即可登录」把关；登录后无权限
的接口返回 403。super 角色被停用期间，仅持 super 的账号过不了登录闸；开
关打开时下次启动自动纠正回启用态（见上节），纠正后该账号恢复登录资格。

变更记录见 [CHANGELOG.md](./CHANGELOG.md)。

## 解剖

- `internal/core` 领域引擎（被所有面与 facade 共用）：授权判定与缓存
  （`permset.go`/`match.go`）、菜单树（`menuset.go`/`tree.go`）、权限点同步
  与标题解析器（`syncperm.go`）、权限点归属菜单（`perm_menu.go`）、数据
  范围（`scope.go`）
- `internal/service/<face>` 面的适配服务（能力包，互不依赖）
- `internal/{model,dao,cache,attr,filter}` 数据与查询资产（模块私有）：
  授予范围守卫在 `dao/grant_boundary.go`（事务内锁定读复判），账号直授
  表为 `rbac_user_permissions`
- `internal/middleware/permcheck.go` 管理端权限校验件（守卫链角色段注入，
  含本人自助路由放行）
- `internal/ecode` 模块私有错误码（号段 101xxx，HTTP 状态映射随码声明）
- `role_hook.go` 管理端默认角色钩子（平台 `AdminRoleHook` 注入位：
  超管判定/自动建号接管）
- `seed.go` super 种子（启动自动保障）；`seed_defaults.go` 默认数据种子
  （`RegisterDefaultSeed` 登记位与启动消费）
- `langs/` 模块 i18n 文案
- `facade.go` 跨模块只读契约（唯一对外出口：`HasPermission`/`RolesOfUser`/
  `ScopeOf`/`UsersWithPermission`——按权限点反查持有用户 id：path 为权限点
  注册形态字面量（含 `:param` 段，目录/域名隔离两形态同义），精确匹配、不展开
  参数段与通配尾缀（与 `HasPermission` 吃请求 path 的通配判定不对称）；启用
  API 点的「启用角色路径 ∪ 账号直授」持有者并集、去重升序，super 不含，无命中
  返回空集；含 `RegisterMenuResolver`/`RegisterTitleResolver` 登记转发）
