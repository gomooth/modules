# Changelog

本模块变更记录，随模块分发；格式沿模板仓：未发布节收新条目，发布时转正式版本节（## <版本>（YYYY-MM-DD））。

## 未发布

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

