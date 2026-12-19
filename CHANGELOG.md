# Changelog

本文件记录模板仓对外可见的变更，发版（tag）必附条目，破坏性变更显式标注。本文件不随 `mooth init` 进入你的项目；`mooth upgrade-template` 在升级报告里展示两版之间的增量，破坏性变更单列。

## v0.5.7（2026-12-19）

脚手架配套与环境下限版：mooth 新增第五个模块内追加命令 `add-migration`（给自有模块追加具名版本化迁移，生成物与 audit 范本同形），模板侧技能、规则与平台命令清单同步；数据库支持下限 PostgreSQL 14+ → 18+，CI 方言矩阵镜像同步。无代码变更。

### 新增

- **`mooth add-migration`**（需 mooth v0.12.3+）：第五个模块内追加命令——给自有模块追加具名版本化迁移，序号按模块自动续、同说明重跑拒绝、模板自带模块与市场模块缺省拒绝（维护模板自身用 `--allow-template-module`，纯具名形态如 audit 同样支持）；生成物与 audit 范本同形，缺省骨架返回跳过哨兵（补齐业务前不记账）；`--model <Struct>` 直接生成 AutoMigrate 体。技能、reference 与规则「所有权」段同步；规则补 `Checksum` 项目模块口径（填引入日期）；「版本化迁移」一节注明机制无额外 PostgreSQL 版本要求

### 变更

- **PostgreSQL 环境下限 14+ → 18+**：`docs/deployment.md`、`docs/configuration.md`、README 的环境要求同步；CI `test:postgres` 服务镜像改 `postgres:18.7-alpine`。机制所用特性（两键咨询锁、`ON CONFLICT DO NOTHING`）不依赖 18 独有能力；14–17 不再列入支持与实测矩阵

## v0.5.6（2026-12-18）

配置分层与密钥外置版：配置按启动期环境叠加覆盖层，密钥等敏感值经变量引用从环境注入、明文不入配置文件；缺配置文件启动报错、不再自动复制样例，环境变量整体覆盖配置键的旧通道退役。同版附具名版本化迁移（可选能力，audit 模块为范本）、TS 契约类型生成 `make gen:types`（可选）与 testhelper 派生 sqlite 库重入误删修复。

### 破坏性变更

- **环境变量整体覆盖配置键退役，统一改走配置值级变量引用**：`QST_SECRET`、`QST_ADMIN_ACCOUNT`、`QST_ADMIN_PASSWORD`、`QST_IDGEN_WORKER_ID`、`QST_ENCRYPTION_KEY`、`QST_DB_DRIVER`、`QST_DB_DSN`、`QST_REDIS_ADDR`、`QST_REDIS_PASSWORD`、`QST_REDIS_DB` 十个环境变量不再被读取（此前按「环境变量 > 配置文件 > 内置默认」直接覆盖对应配置键）。存量项目升级后须在配置文件对应键改写变量引用（如 `secret = "${SECRET}"`），变量值放进程环境、`.env` 文件或平台 secret 注入（机制见「新增」）——引用按字面变量名展开、不再施加 `QST_ENV_PREFIX` 前缀，存量带前缀的变量名在引用里原样写出即可（如 `${QST_SECRET}`）。不改写的部署按配置文件原值运行：生产形态下出厂默认 `[app].secret` 会被启动拦截，其余键可能静默回落配置文件明文值。`<前缀>_APP_ENV` 保留，语义收敛为启动期环境标识输入（见「新增」）：决定叠加的覆盖层档位并写入最终配置的 `[app].env`，不再有「环境变量 > 配置文件」的整体覆盖通道。旧变量到配置键的对应（示例以无前缀写法给出）：

  | 旧环境变量 | 配置键 | 改写示例 |
  |---|---|---|
  | `<前缀>_SECRET` | `[app].secret` | `secret = "${SECRET}"` |
  | `<前缀>_ENCRYPTION_KEY` | `[app].encryption_key` | `encryption_key = "${ENCRYPTION_KEY:-}"` |
  | `<前缀>_ADMIN_ACCOUNT` / `<前缀>_ADMIN_PASSWORD` | `[app.admin].account` / `[app.admin].password` | `account = "${ADMIN_ACCOUNT:-admin}"`、`password = "${ADMIN_PASSWORD:-}"` |
  | `<前缀>_DB_DRIVER` / `<前缀>_DB_DSN` | `[[data.persistent.connects]]` 中 `platform` 连接的 `type` / `dsn` | `type = "mysql"`（枚举值直接写）、`dsn = "${DB_DSN}"` |
  | `<前缀>_REDIS_ADDR` / `<前缀>_REDIS_PASSWORD` | `[data.redis]`、`[data.cache.redis]`、`[data.locker.redis]`、`[consumer.redis]`、`[producer.redis]` 五处的 `addr` / `auth` | `addr = "${REDIS_ADDR:-127.0.0.1:6379}"`、`auth = "${REDIS_AUTH:-}"` |

  **`<前缀>_IDGEN_WORKER_ID` 与 `<前缀>_REDIS_DB` 是数值键，不能走 `${VAR}`**（变量引用只替换字符串值）——须直接写进配置文件或覆盖层（`config.<档位>.toml`）；多实例部署的机器 ID 尤其注意，不写则静默回落 `0`
- **缺配置文件启动报错，不再自动复制 example**：`config.toml` 不存在（含 `-conf` 显式指向不存在的文件）时启动报错并指明起步操作。本地起步两条路径：`mooth init` 初始化项目（自动生成 `config.toml` 与 `.env`）；或在既有项目手工复制 example 后，按其文件头注释在同目录创建 `.env`（至少 `SECRET` 与 `QST_APP_ENV=local`）并以 `./main -env=local` 启动（`.env` 已给档位可省旗标）
- **`app.clear_config_file` / `app.clear_example_file` 退役**：两个开发期清理开关连同 example 中的键一并删除。存量配置带这两个键时启动与热重载按未识别键告警（不影响运行），从配置文件删除即可
- **数值取值校验收口**：数值键负数与越界取值从「静默取缺省 / 消费点收敛 / 启动期报」改为**解析期报错**（存量配置带负值升级后启动失败，报错点名键、实际取值与合法范围；启动与热重载同口径——重载候选校验不过即拒绝整次重载）；`app.trace.sample_ratio` 不再在消费点收敛到 0-1（合法 0.0-1.0，0 = 全丢弃）、`app.idgen_worker_id` 范围检查提前到解析期（合法 0-1023，0 = 单进程形态）。存量配置迁移：按报错文案改为合法值，或删键取缺省（0 = 取缺省的键语义不变）
- **远程配置仅 https**：`-conf` 为 `http://` 远程地址缺省启动报错（文案点名 `-conf-allow-http`），加该旗标显式放行才能启动，放行后解析仍告警——明文链路上配置与签名可被整体替换（攻击者连 `.sig` 一起换，验签防不住）。存量以 `http://` 远程配置启动的部署二选一迁移：配置中心改用 https，或启动命令显式加 `-conf-allow-http`

### 新增

- **配置分层覆盖**：启动期环境标识选定档位（`prod`/`local`/`test`）后叠加主配置同目录的覆盖层 `<主文件去扩展名>.<档位>.toml`（如 `config.toml` 的 local 档即 `config.local.toml`）；合并规则为表深合并、标量覆盖、`[[x]]` 表数组追加、`x = [...]` 静态数组整体替换。覆盖层缺失不算错误；引入基线没有的顶层段告警一次（段照常并入）
- **配置值级变量引用**：任意字符串值可写 `${VAR}`（未设置展开为空串）、`${VAR:-缺省}`（未设置或为空取缺省值）、`${VAR:?消息}`（未设置或为空启动报错，文案含配置键路径与变量名）；`$${` 转义为字面 `${`。只替换字符串值，一轮替换不递归；变量值只落到被引用的键上、不参与结构解析（值里的引号、换行与段头不构成注入面）。变量值为 `file:<路径>` 时读文件内容作为取值（Docker secrets 约定），文件缺失或为空启动报错
- **`.env` 文件**：位于首个主配置同目录（`-env-file=<路径>` 另指定），格式与 docker compose 的 `.env` 兼容（首行 UTF-8 BOM 剥离，解析失败报错带文件路径）；作变量引用的回退变量源，取值优先级为进程环境 > `.env`，文件不存在按未提供处理；参与热重载
- **`-conf` 多主文件**：多个路径逗号分隔、依序合并（后者表深合并覆盖前者），远程 URL 用法不变（多值中至多一个远程 URL——都落同一个本地文件，多个解析报错）
- **`-env` / `-env-file` 旗标与环境标识四级优先级**：环境标识按 `-env=<档位>` 旗标 > 环境变量 `<前缀>_APP_ENV` > `.env` 文件的 `<前缀>_APP_ENV` > 配置 `[app].env` 取值，命中值决定叠加的覆盖层并写入最终配置（出厂密钥拦截、CORS 白名单等按最终环境判定）；未识别取值按生产形态处理并告警，且不参与选层（不叠加覆盖层）。`[app].env` 写成变量引用不参与选层（档位推导在变量展开之前）——环境标识经旗标或 `<前缀>_APP_ENV` 给出
- **热重载监听文件集合**：watcher 监听加载链给出的监听集合——启动实际读取的文件（主配置文件含多主文件、叠加的覆盖层与 `.env`）外加启动时缺席的 `.env` 与当前档位的覆盖层（运行期才创建的同样触发重载），任一变更即以启动时的同一份入参重跑加载链；重载触及不可热段时整次拒绝（候选配置不生效、当前配置保留旧值，同次落盘的可热段变更也不单独生效，error 日志列出需重启的变更字段），拒绝无粘性
- **模块声明式配置结构体**：`config.RegisterModuleConfig[Config]("<名>")` 登记、`config.Module[Config]("<名>")` 读取；段内未声明的键与平台段同口径告警、类型写错启动报错；登记名不在装配清单告警
- **远程配置签名校验与更新感知**：`-conf` 为远程 URL 时可经 `-conf-pubkey=<公钥文件>` 开启 ed25519 验签（PEM 或 base64 裸 32 字节公钥）——远程须在同一 URL 路径后加 `.sig` 发布签名文件（base64 编码的 64 字节签名，单行或折行均可；验签对象是配置原始字节，发布链路改写内容即验签失败）；启动期验签失败拒绝启动，运行期验签失败告警并保留旧配置；不给公钥启动 WARN（配置中心到进程的链路无完整性校验，生产建议开启）；`-conf` 为本地路径（显式或缺省路径）时公钥不生效、启动告警忽略。**轮询**：`[app].config_poll_interval`（整数秒，未配置取 60 秒、显式 0 关闭、负数解析期报错；轮询器启动期读入，改后需重启）——条件请求（ETag/Last-Modified）无变化不下载，服务端不支持条件请求则回退比对内容，无变化不触发重载；拉取失败告警并保留旧配置，连续失败 3 次起升级 error，成功一次归零。**SIGHUP 手动触发**（`kill -HUP <pid>`）：远程模式重拉一次、拉取成功即无条件重载（无变化静默——watch 关闭时它是本地覆盖层与 `.env` 改动的生效通道），本地模式直接重读文件；轮询、SIGHUP 与 watcher 三个入口经同一重载链互斥串行。传输防护：单次拉取总超时 10 秒、重定向至多 10 跳且拒绝 https→http 降级，响应体上限 10 MiB、签名文件 4 KiB（超限报错不落盘）；日志与错误文案点名的远程地址为脱敏形态（`scheme://host/path`，查询串令牌不进日志）；`-conf` 多主文件中远程 URL 至多一个，多个解析报错
- **具名版本化迁移（可选能力）**：`registry.RegisterMigrationVersioned` 登记 forward-only 迁移，账本 `schema_migrations`；PostgreSQL 会话咨询锁按 schema 派生两键、有界等待；先记后跑认领；`ErrMigrationSkipped` 支持门控建表；`Checksum` 字段 fail-loud（账本与代码不等启动报错）；连接池 `max_open = 1` 退化为无锁/先跑后记并告警。audit 模块改走具名（三条迁移名固定），平台 store 与 account 保留基线闭包；基线闭包在 PostgreSQL 上于迁移锁下串行执行。规则见 `.claude/rules/versioned-migrations.md`
- **TS 契约类型生成（可选）**：`make gen:types`（tygo）按 `tygo.yaml` 从契约结构体生成 TypeScript 类型到 `storage/.gen/`；标签约定见 `.claude/rules/tygo.md`

### 变更

- **example 密钥类键改为变量引用形态**：`app.secret`、`app.encryption_key`、管理员账号密码、各 Redis auth、数据库 DSN 均写作 `${VAR}` 形态（或带缺省值），明文不入仓；`[app].env` 与上述两个清理键从 example 删除，环境标识经 `-env` 旗标或 `.env` / 环境变量的 `<前缀>_APP_ENV` 给出
- **Dockerfile 缺省按生产形态起**：镜像 `ENV ENV="prod"` 并经 `CMD` 传 `-env=${ENV}`——本地调试 `-e ENV=local` 覆盖
- **模块私有配置段嵌套表整棵进 `Extras`**：`[modules.<name>]` 段内嵌套表不以表头声明亦可（隐式中间表形态 `[modules.<name>.a.b]`），整棵子树随表值可达、不再按未识别键告警
- **CI 测试流水线零配置**：`config.ci.toml` 退役（升级时随模板删除传播——只对本地未改动的文件成立：本地改过的会被保留并在升级报告里列出，文件留在仓库则「只跟踪 example」守护转红，须手工 `git rm`），`.gitlab-ci.yml` 的测试作业不再复制或改写任何配置文件——测试进程的 redis/cache/locker 开关由 testhelper 程序化置位，Redis 地址经 `TEST_REDIS_ADDR` 变量传入（CI 作业经 `variables` 传 `redis:6379`），PostgreSQL 档经 `PG_TEST_DSN` 把 `platform` 连接切换为 PostgreSQL（配置无该连接名则报错，且是硬失败——把 `platform` 连接改过名的项目在该档会跑不起来，须把连接名改回 `platform`，或在 `test:postgres` 作业里改用别的连接名方案）；凭证加密密钥与 JWT 签发密钥在配置留空时注入固定测试值（登录签发链在 CI 开箱可用）。仓库只跟踪 example 配置（`storage/.gitignore` 白名单只放行 example，守护测试 `TestOnlyExampleConfigTracked` 把关）；本地 `make test` 仍读开发者自己的 `config.toml`，无配置文件时（如 CI）锚定 example。存量项目的 CI 若自定义过 `.gitlab-ci.yml`：删除其中复制/改写配置文件的行（cp/sed），改为在作业 `variables` 传 `TEST_REDIS_ADDR`；本地跑全量测试需要 Redis，没有则起一个（仓库自带 compose 栈即可）。另需知道 Redis 不可达时的失败形态：重档包整包跳过且退出码 0、流水线仍绿——流水线变量写错不会以红灯暴露
- **模块私有配置段纳入不可热重载边界**：`[modules.*]` 变更需重启（此前模块私有键热改即时生效）；`Extras` 保留为未声明结构体模块的回退，退役随 rbac 迁移
- **数值缺省集中到 `internal/config/defaults.go`（单点）**：各数值键挂取值方法、消费点改调方法补齐缺省（缺省值单一来源）；`httpserver.DefaultShutdownTimeout`、account 模块内 `DefaultAccessTokenTTLSeconds` 与登录限流缺省常量删除，引用方改用 config 包；`[server.<port>.cache].default_ttl` 缺省 300 秒显式传依赖包（不再依赖包内建缺省）；example 与文档写着的缺省数字由守护测试与常量对拍（`TestExampleDefaultNumbersMatchConstants`、`TestDocsDefaultNumbersMatchConstants`），任一侧漂移即测试失败
- **CI `test:postgres` 默认分支自动触发（定时流水线除外，仍可手动）、其余手动**；`internal/database` 的 PostgreSQL 用例改为按 `PG_TEST_DSN` 门控（此前在 CI 该作业里被静默跳过）；audit 关闭态迁移由「不执行」改为「返回跳过哨兵、不记账」（表与账本结果等价；目标连接名取不到改为启动报错）
- **迁移解锁语句加 5 秒超时上限**：解锁不随调用方 ctx 取消（锁必须释放），网络黑洞上无上限的解锁会挂死启动/关闭流程——超时（或失败）同样丢弃连接（会话级锁随连接关闭消亡）
- **`registry.Migrations()` 改返回副本**（与 `MigrationsVersioned()` 同口径），外部改动不再波及登记表
- **tygo 请求字段 `[]uint8` 显式 `tstype:"number[]"`**：tygo 把 `[]uint8` 特判为字节串生成 string，与实体的数值切片（`[]int8` → `number[]`）分裂两形态；覆写后请求与实体同字段同型（`make gen:types` 产物同步）

### 修复

- **testhelper 派生 sqlite 库重入误删**：每轮 setup 重解析配置的项目第二轮起派生文件被删、连接转只读（`SQLITE_READONLY`）；改为按本进程派生名集合判定首次清理

## v0.5.5（2026-12-17）

守护与文档小修版：测试钩子红线守护放宽、两处 ecode 文件头残缺修复、`add-module --dry-run` 用法文档。

### 变更

- 守护测试 `TestForTestHooksNotInProduction` 放宽为「任何以 `ForTest` 结尾的函数不得在生产代码（非 `_test.go`）中被调用」（定义行不计）：原只匹配 `Reset*ForTest` / `Unregister*ForTest` 两类复位钩子，`Set*ForTest` / `Inject*ForTest` 等注入缝被生产代码误调用时漏检。存量项目若生产代码里有此类调用，升级后该守护转红——按提示移回测试代码即可

### 修复

- example 与 audit 模块 ecode 文件头「（ ，号段 Nxxx）」残缺括号（号段迁移时占位被清空留下的痕迹）

### 配套

- mooth ≥ v0.12.1：`mooth add-module <name> --dry-run` 预演（走完取名、特征闸、依赖与幂等校验后输出变更摘要，不写入）；旧版 mooth 无此旗标

## v0.5.4（2026-12-16）

账号增强版：用户邮箱全链路、禁用/删除/收回超管即时踢下线、用户软删除端点、用户域领域审计，以及供角色模块接管默认角色与自助路由放行的两个 `registry` 注入位；配套 `gomooth/pkg` v0.15.2。

### 新增

- 用户邮箱全链路：`users` 表新增 `email` 列；管理端建用户可选填邮箱，改用户支持不改/清空/覆盖（`email` 不传或传 null=不改、传空串=清空、传值=覆盖）；格式非法返回 400（业务码 11015）；用户列表/详情与账号简介（`UserBrief`）携带 `account`/`email`；列表 `keyword` 检索扩为账号/昵称/邮箱三列模糊匹配（`%`/`_` 按字面匹配）
- 管理端禁用、删除、收回超管身份即时踢下线：操作落库后该账号在管理端口的既有登录态即刻失效——无状态会话形态经短期封禁标记实现（未启用 Redis 时降级为等 access token 自然过期），有状态会话由会话存储清理直接踢下线
- 用户软删除端点 `DELETE /admin/account/users/:id`：单表标记删除，列表不再出现，账号名随之进入保留
- 用户域领域审计：管理端建/改/删用户发出领域审计事件（经 `shared/audit` 契约），audit 模块消费者落库
- `registry` 两个注入位：`RegisterAdminRoleHook`（管理端默认角色钩子，角色模块据此接管自动建号/超管判定，`IsSuper` 必填、其余三函数可选）与 `RegisterSelfServiceRoute`（本人自助路由登记——登出、改密等，供授权模块按端口 + method + 路由模板精确放行；account 已登记登出与改密两条）

### 变更

- 账号管理防线（以下操作均被业务码拒绝）：禁用当前登录账号、或删除当前登录的非超管账号（11016）；删除超管账号、或禁用保留账号 id 1（11017）——超管之间可互相禁用（id 1 除外）；创建/修改撞到已软删账号的账号名（11018）；非超管修改/禁用超管账号或授予超管身份（11019）
- 账号名占用不随软删释放的既有约定不变：新增的撞软删行拒绝（11018）只落在管理端建号/改名路径，按账号名复活软删用户的建号路径（如第三方登录）既有行为不变
- 管理端守卫链在面绑定与角色段之间插入短期封禁段（仅无状态会话形态）：授权模块登记的角色校验件起始位后移一件，校验语义不变
- 控制器校验错误出口：`Validate()` 返回的错误已携带业务码时原样透传，不再一律折为通用参数错误码

### 配套

- `gomooth/pkg` v0.15.2
- 关闭自动迁移（`auto_migrate = false`）的部署须手工执行 `ALTER TABLE users ADD COLUMN email VARCHAR(255) NOT NULL DEFAULT ''`，并重建视图 `DROP VIEW vw_users; CREATE VIEW vw_users AS SELECT u.* FROM users AS u;`（视图列清单在建视图时固化，漏重建则管理端用户列表邮箱为空、邮箱关键词检索报未知列）；自动迁移开启的部署无需额外步骤（`vw_users` 视图每次启动随迁移自动重建）

## v0.5.3（2026-12-16）

升级通道结构版：mooth 仓根落点收进 `.mooth/` 命名空间（永久双读旧路径，`mooth upgrade-template` 成功时自动迁移存量项目）；`mooth upgrade-template` 引入文件所有权策略——`CHANGELOG.md`、`CLAUDE.md`、`README.md`、`LICENSE.md` 与 `.claude/rules/project/` 归项目所有、升级永不覆盖，`.gitignore` 双边修改先自动三方合并，升级报告展示上游变更记录（破坏性变更单列）；模板 `CLAUDE.md` 一分为二，平台说明归 `.claude/CLAUDE.md`。配套 mooth v0.12.0。

### 破坏性变更

- **仓根 mooth 落点收拢到 `.mooth/`**：`.mooth-origin`、`.mooth-layout`、`.mooth-engines.toml`、升级备份与 gen-api 备份目录全部迁入 `.mooth/`（`.mooth/origin`、`.mooth/layout`、`.mooth/engines.toml`、`.mooth/upgrade/backup/`、`.mooth/gen-backup/`）。存量项目零手工迁移：`mooth upgrade-template` 成功时自动迁入被跟踪文件；旧版 mooth 读不到新布局标记时只告警放行——升级模板后请同步升级 mooth
- **`CLAUDE.md` 一分为二，`CHANGELOG.md` 不再随 `mooth init` 出生**：平台说明迁入 `.claude/CLAUDE.md`（平台权威，随升级更新），根 `CLAUDE.md` 归项目说明；`CHANGELOG.md`、`README.md`、`LICENSE.md` 与 `.claude/rules/project/` 同为项目权威文件，`mooth upgrade-template` 对它们永不接收、永不复活，模板的变更记录改经升级报告展示。存量项目升级后：根 `CLAUDE.md` 里的平台内容可删除，`CHANGELOG.md` 里的模板版本节可删除

### 配套要求

- mooth ≥ v0.12.0（`.mooth/` 布局、文件所有权策略表、升级报告展示变更记录）

## v0.5.2（2026-12-11）

数据完整性、安全加固与运行可靠性版：修复出厂形态下会丢数据、锁死登录或留下注入面的缺陷，补上请求体上限与安全响应头两道协议级防线；兑现停机次序、定时任务防重入与单轮超时、消息失败安置与毒消息处理、三端口 HTTP 缓存、PostgreSQL 14+ 迁移与测试矩阵、管理端注入位可组合及配置面告警；并入下游项目通用层吸收——worker 运行形态与形态作用域启动钩子、平台凭证加密、启动配置环境变量覆盖与 secrets 文件引用、领域审计事件落库，并修复 redis 消息生产者不遵守配置库号与密码的静默丢消息缺陷。依赖升版：`mq v0.9.2`、`mq-redis v0.9.2`。

### 破坏性变更

- **入参不再做 HTML 实体化**：全局入参过滤器此前以严格策略净化所有请求入参（JSON、表单、查询参数），业务拿到的是被改写后的值——昵称与带参 URL 入库即变样（`Tom & Jerry` 存成 `Tom &amp; Jerry`），`<` 起始的片段当标签整段丢弃（`a&b<c` 存成 `a&amp;b`）。现原样入库、原样回显。**曾依赖「入库前被改写」的存量数据需自行复核**（升级不改写存量数据）。需要净化的路由改为显式开启：`middleware.WithXSSRouteFieldPolicy("<路由模板>", xss.PolicyUGC, "<字段>")`，须在 `WithXSSGlobalPolicy` 之后调用
- **后端不再对入参做 XSS 兜底**：防线改为安全响应头 + 上传类型与扩展名白名单 + 头像地址校验，其余靠前端输出时的文本插值。自行新增的接口若把用户输入拼进 HTML 页面，须在输出侧转义
- **登录资格以用户持有的角色行为准**（不再读单值的「当前选择角色」字段）：经管理端接口创建的超管（含同时持有普通用户角色者）不再能登录用户端；当前选择角色为超管、但未绑定超管角色行的账号，登用户端由拒绝变为允许，登管理端由允许变为 401——补插 `user_roles` 行即可恢复管理端登录
- **头像地址校验**（管理端建用户 / 改用户）：只接受站内路径与 http(s) 地址。此前被接受的协议相对地址（`//cdn.example.com/a.png`）与不以 `/` 开头的相对路径（`static/a.png`）现在返回 400——须写全 scheme 或以 `/` 开头；脚本协议（`javascript:`、`data:`）、`/\host` 形态与含控制字符的地址一律拒绝。升级不清理已入库的存量头像地址：校验只拦新写入，`ShowAvatarURL()` 仍原样返回存量值
- **安全响应头三端口统一下发**：`X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY`、`Content-Security-Policy: default-src 'none'; frame-ancestors 'none'`。`/storage` 下的静态文件（含上传的 PDF 等附件）不可再被 iframe / embed 内嵌预览；`<img>`、`<video>` 引用与下载不受影响。HSTS 仍由反向代理层设置
- **请求体上限缺省 10MiB，超限返回 413**（`[server].max_body_bytes`，三端口共用，热重载）。此前用户端与管理端的 JSON 与表单请求体经入参过滤器带 10MiB 上限、超限返回 400，多部分表单（含简单上传）单段上限 32MiB、总量无上限，开放面无协议级上限；现在是三端口统一 10MiB。实际变化三处：超限状态码 400→413、简单上传单文件 32MiB→10MiB、开放面从无上限到 10MiB。单次请求体超过 10MiB 的客户端需调大该值或改用分块上传；base64 上传通道因编码膨胀，实际可用约 7.5MiB（与此前相同）
- **分块上传块编号改为从 0 起**：首块 0、末块 `chunks-total - 1`（与前端库 huge-uploader 的约定一致；此前两种编号约定都无法走通）。分块数上限 100、合并后大小上限 200MiB；类型与扩展名白名单与简单上传同口径（图片 png/jpg/jpeg/gif、视频 mp4、附件 doc/docx/xls/xlsx/ppt/pptx/pdf）
- **请求回显端点 `/endpoint` 仅非生产环境挂载**：`env=prod` 下返回 404（它把未脱敏的请求头与请求体写入日志）
- **定时任务默认单轮超时 1 小时**（`[job].timeout`，整数秒，缺省 `3600`；`0` 表示关闭；负数启动报错；不支持热重载）：此前定时任务无超时限制，卡住的任务会无限占用轮次。现在每轮默认受 1 小时超时约束，任务登记项声明 `registry.Job.Timeout`（`> 0`）时优先生效；超时经轮次 `ctx` 取消传达，超时轮记入 `failed_jobs`（原因以「超时：」开头）。合法耗时超过 1 小时的任务须在登记项显式声明 `Timeout` 或调整/关闭 `[job].timeout`；任务体须响应传入的 `ctx` 才会在超时后停止
- **消费者业务处理器 panic 统一转为处理失败**：此前业务处理器 panic 会穿透到 MQ 引擎的 panic 自愈逻辑（redis 引擎下整条队列停摆且不入失败表，kafka 缺省同步模式下消息被静默越过，rabbitmq 持续重投）。现在桥接层在 `Handle` 内捕获业务 panic 并转为错误，按引擎重试策略重试，耗尽后落入 `failed_listeners` 并确认，各引擎行为一致（引擎自身的内部异常自愈不受影响）
- **环境标识 `[app].env` 未识别取值按生产形态处理并告警**：合法取值收拢为单一权威表（`prod`/`production`、`local`/`localhost`、`test`/`qa`，大小写不敏感）。此前留空或拼错（如 `dev`、`staging`）一律按非生产处理——跨域全放行、出厂默认密钥拦截不触发、开启 Gin 调试模式、挂载 `/endpoint` 请求回显端点及调试日志开关。现在只有显式的本地与测试取值才是非生产，其余取值与留空一律按生产形态处理（启动与热重载均告警）。使用 `dev`、`staging` 等自定义取值或留空的部署，升级后须更换出厂默认 `[app].secret` 并配置端口 CORS 白名单，或显式改为表内非生产取值
- **无业务码的 5xx 内部错误不再直出原始文案**：此前不带业务码且 HTTP 状态为 5xx 的内部错误（`xcode.CodeNone`，错误码 `-1`）会把原始错误文案直接返回给客户端。现在共享响应出口统一替换为通用内部错误文案（`xcode.InternalServerError`），原始错误与调用栈仅写入错误日志；带业务码的错误（含 400 参数校验文案与带码 5xx 业务错误）及无码 4xx 仍原样返回
- **HTTP 缓存改为显式开启与白名单路由规则，`[server.openapi.cache]` 恢复**：此前用户端与管理端的缓存件挂在鉴权之前，自行解析令牌且无路由规则配置入口（配置按用户维度规则后未登录请求返回 500、命中回放直接跳过鉴权）；开放面缓存件随端口直挂在鉴权之前且无独立开关（主 `[data.redis]` 启用即挂载，未配规则时直通，缓存键取明文 `App-Id` 请求头，启用规则后已停用应用仍可命中历史缓存）。现在三端口同构经 `[server.<port>.cache]` 配置（`enabled` 缺省 `false`，规则为白名单、不列不缓存）：受保护路由的缓存件挂在鉴权守卫链尾，用户/应用身份取上下文，未登录、无权限、跨面令牌与已停用应用均到不了缓存；开放面恒按应用维度分键（不支持 `by_user = false`，规则写 `scope = "public"` 启动报错）；用户端/管理端的公开（无鉴权）GET 路由须在规则中显式声明 `scope = "public"` 走引擎级匿名缓存通道（守卫链首环打受保护标记，公开规则误指受保护路由时不生效并按路由告警一次）。面级中间件空注册由启动期 panic 改为不挂任何件
- **管理端角色校验与登录资格闸注入位改为可组合，旧单值读取函数删除**：此前 `registry.RegisterAdminRoleCheck` 与 `registry.RegisterAdminLoginGate` 为单值登记，后登记者静默覆盖先登记者。现在改为按注册序追加——守卫依次挂载全部角色校验件（任一拒绝即止），登录要求全部资格闸通过；链为空时走出厂默认，非空时出厂默认不叠加。读取函数更名为 `registry.AdminRoleChecks()` / `registry.AdminLoginGates()` 并返回切片副本，旧单值读取函数 `registry.AdminRoleCheck()` / `registry.AdminLoginGate()` 已删除（登记函数名不变）。直接调用旧读取函数的代码须改用复数读取函数
- **消息生产者关闭时机后移到全部运行器停止之后**：此前在 `-mode=all` 逆序停机中，消息生产者随消费运行器 `queuer.Shutdown` 第一个被关闭，早于定时任务在途轮次等待与 HTTP 端口排空（引擎关闭出错时还会跳过生产者关闭），且非消费运行形态与一次性命令形态从不优雅关闭生产者。现在消费运行器不再关闭生产者，改为在 `bootstrap` 全部运行器停止之后、`global.Release` 基础设施释放之前统一关闭（独立 15 秒超时），一次性命令形态同构补齐。模块注册在 `global.Release` 中的释放钩子在停机期不再能发送 MQ 消息
- **管理端修改用户后重算「当前选择角色」**：此前修改用户不更新 `checked_genre`，移除超管角色后该字段仍残留超管值。现在若原值仍在新角色集内则保持，否则取新角色集的最大值（与创建用户同口径）
- **管理端上传接口 `business` 路径参数非法值由 500 改为 400**：此前简单上传、Base64 上传与分块上传的 `business` 路径参数在请求层不校验，非法值落到服务层分支后以无业务码 500 及内部文案返回。现在请求层拒绝 `articles`/`icons`/`banners` 之外的取值并返回 400 参数错误
- **删除无读取方的 Kafka 消费在线标记**：此前仅在 Kafka 消费模式下向 Redis 写入并每 20 秒续期键 `serverRunningState:consumer:queuer`（TTL 60 秒），全仓与依赖引擎均无读取方。现整特性移除并删除 `global.GetServerRunningFlagKey`

### 依赖升版携带的修复

- **MQ 消费循环自愈重启的停机竞态修复**（`mq v0.9.2`）：panic 自愈重启的 goroutine 改按整个生命期计账——停机等待严格等到重启循环退出，不再在退避等待的间隙提前放行（曾可能等待提前返回、重启轮仍在运行而访问已释放的资源，并存在从零计数的竞态）。停机请保持「先 cancel 再 Wait」：只 Wait 不 cancel 时，若任务持续 panic，自愈循环不会自行停机、Wait 将一直等待
- **mq-redis 引擎消费者注册参数校验对齐其余引擎**（`mq-redis v0.9.2`）：空队列名 / nil handler 的 `Register` 由「记日志后静默忽略、队列零消费者」改为返回错误——v0.5.1 已按「四引擎一致」预告，redis 引擎自本版生效；曾依赖静默形态的装配代码会拿到此前被吞掉的错误

### 新增

- **协议级请求体上限**：中间件与配置键 `[server].max_body_bytes`（`<=0` 取缺省 10MiB）
- **安全响应头中间件**：用户端、管理端、开放面三条全局链
- **未识别的配置键告警**：启动与热重载时告警并列出键名（此前静默忽略——CI 配置带着退役段跑了三个版本未被发现）
- **定时任务单轮超时配置**：新增 `[job].timeout` 配置项（整数秒，缺省 3600，0 关闭，不可热重载）与 `registry.Job.Timeout` 任务级覆盖字段
- **无状态访问令牌寿命可配置**：新增 `[app].access_token_ttl`（整数秒，未配置或 `<= 0` 取 1800 即 30 分钟，启动期首次读取定形，不可热重载），替代模板内常量；文档同步明确无状态形态下登出与改密只吊销刷新凭证、已签发 access 到期前仍可用——残留窗口上限即 `[app].access_token_ttl` 加验签宽限（30 秒）
- **三端口 HTTP 缓存规则配置与公开路由匿名缓存**：`[server.user.cache]`、`[server.admin.cache]`、`[server.openapi.cache]` 新增 `default_ttl` 与 `[[server.<port>.cache.rules]]`（`path`/`ttl`/`by_user`/`skip_query`/`scope`），三段整段登记为不可热重载，启动期校验规则合法性；用户端/管理端支持 `scope = "public"` 公开路由匿名缓存与受保护路由标记安全闸；开放面规则写 `scope = "public"` 或 `by_user = false` 启动报错（恒按应用维度、无公开匿名缓存通道）
- **消费失败安置与补偿扩展**：`registry.Consumer` 新增原生处理器字段 `Handler mq.IHandler`（与 `Handle` 互斥、须恰填其一，透传引擎原始消息）；实现 `mq.DeadLetterHandler` 时重试耗尽优先执行业务死信补偿，成功后平台写入「已处理、已补偿」留痕记录（默认列表不展示、不重放），失败或 panic 回落平台落库；`failed_listeners` 新增 `engine` 来源引擎列并在 `failed:list` 中输出；新增 `failedstore.FailureReason` 统一格式化失败原因与调用栈
- **PostgreSQL 14+ 完整支持与 CI 测试作业**：`database.AutoMigrateWithComment` 按方言分派——PostgreSQL 建表后经 `COMMENT ON TABLE` 落表注释，自动创建共享触发器函数 `gorm_set_updated_at()` 与每表 `BEFORE UPDATE` 触发器（需 PostgreSQL 14+ 的 `CREATE OR REPLACE TRIGGER`），并对齐自增主键序列（导出 `database.AlignSequence`）；未适配方言不再携带 MySQL 表选项。`testhelper` 新增 PostgreSQL 进程级独立 schema 隔离（`test_t<pid>`，退出时 `DROP SCHEMA CASCADE`）；`.gitlab-ci.yml` 新增手动触发的 `test:postgres` 作业；文档补齐三种数据库支持口径与方言语义差异
- **模块私有配置段核对告警**：装配层在模块注册后将已注册模块名交给配置解析器，启动与热重载时对无对应模块的 `[modules.<name>]` 段名及未消费的嵌套键（四段及以上且三段前缀未进模块私有配置表）点名告警
- **worker 运行形态与形态作用域启动钩子**：`-mode=worker` 为定时任务+消息消费的组合形态（后台 worker 进程，分进程部署的异步合一形态）；运行形态名收敛为 `registry.Mode*` 常量单点；新增 `registry.RegisterBootHookScoped`——只属于某一形态的启动职责（如常驻同步器只随 api 进程）按形态登记，其余进程不执行；全形态都要跑的启动职责仍走普通启动钩子
- **平台凭证加密机制**：`internal/secrets`（AES-256-GCM，密文带 `enc:v1:` 版本前缀）。密钥取 `[app].encryption_key`（32 字节随机数 base64），留空 = 不启用——保存或使用凭证的接口返回「未配置凭证加密密钥」，**绝不静默退化为明文落库**；留空仅启动期告警；不支持热重载，已有加密数据后请勿更换密钥
- **启动配置环境变量覆盖与 secrets 文件引用**：启动必需项支持 `环境变量 > 配置文件 > 内置默认`（compose / Docker secrets 注入），覆盖 `[app]` 五项、platform 连接（driver/dsn）、五处 redis 段（addr/password/db）；变量前缀经 `QST_ENV_PREFIX` 配置（缺省 `QST`，克隆项目可保留自有品牌变量名）；值形如 `file:<路径>` 时读文件内容（Docker secrets 约定），文件缺失或为空启动报错；非空才覆盖，纯空白等价未设置
- **启动期告警 `[app].secret` 空值**：空 secret 能通过启动期其余全部检查，进程看似健康、直到首次登录签发 JWT 才失败——现校验期告警点名配置键
- **领域审计事件**：各模块 service 在写路径经 `shared/audit.Emit` / `EmitChange` 发出领域审计事件（操作者、对象、前后状态快照），经 MQ topic `audit.domain` 由 audit 模块消费者落库 `domain_audit_logs`；操作者由 account 守卫链尾注入请求 ctx（`shared/audit.Actor`）；审计关闭时与 HTTP 级采集同一门控；消费失败进重试与失败落库，事件丢失必须可见。审计掩码词表补 `kubeconfig`

### 修复

- **空表自增起点抬到 2，用户 id 1 保留给种子管理员**：三种数据库迁移统一把空表自增起点抬到 2（MySQL `AUTO_INCREMENT = 2`、sqlite 补序列行且只抬不降、PostgreSQL 空表序列复位为 2），`AlignSequence` 语义同步。此前空库上种子管理员创建前若有业务用户注册，会抢到 id 1，种子自举按显式 id 1 插入即撞主键、启动失败且无法自愈；现在业务数据从 id 2 起，id 1 恒留给种子管理员，启动种子占用检查仍会告警存量库 id 1 已被占用的情形（处置办法见 rbac 模块文档）
- **编辑过种子管理员后重启必失败**：修改接口全删重插角色行、换掉主键，种子自举按固定主键定位而撞唯一索引——自举改按唯一键定位角色行，修改保留角色行主键
- **经管理端接口创建的超管登不进管理端**：创建不写「当前选择角色」而登录资格读它——登录资格改查角色行；创建时当前选择角色取提交角色中的最大值
- **角色值域无校验**：非法角色值可入库，该账号登录即报错，对现有超管塞入非法值可把管理端锁死——建用户 / 改用户校验角色值域，非法值返回 400
- **建用户 / 改用户响应的 `genres` 与提交的角色无关**：建用户响应恒为 `[0]`，改用户响应回显的是修改前的角色集——现在回显库内真实角色；登录资料的角色数组去重（普通用户曾回显重复元素）
- **分块上传通道无类型与扩展名白名单**（`.html` 可落到对外静态目录且无认证可达）——白名单、合并前检查缺块与大小、中途失败清理残留（编号约定见「破坏性变更」）
- **镜像内版本号、提交哈希、构建时间恒为 `dev` / `unknown`**：构建阶段基础镜像不带 git，且未注入构建时间——构建阶段安装 git 并注入构建时间，`-version` 三项与 `/healthz` 的构建时间均为真实值（以源码包构建或容器内 git 取值失败时仍为 `dev` / `unknown`）
- 配置文件带未识别键时静默忽略（见「新增」）；CI 配置对齐样例并加对拍守护
- **定时任务同进程防重入与 panic 落库**：运行器在取分布式锁之前新增任务名级进程互斥，拦截同进程上一轮未结束时的重叠调度（此前分布式锁同实例可重入，轮次耗时超过间隔即同进程并发）；任务体 panic 在适配层转为错误交回包装链，统一落入 `failed_jobs`（此前仅记日志与指标不入表；重放路径同步移除 panic 重复落库，失败原因列由仅存栈文本改为可读原因加调用栈）
- **消费失败安置结果回传与就地退避重试**：消费处理器桥接层实现 `mq.DeadLetterHandler`，重试耗尽后经不受取消影响的上下文写入 `failed_listeners`，落库成功才确认消息（此前使用无返回值的引擎级失败回调，落库失败仅记日志而消息照常确认；库句柄为空现返回 `ErrDBNil`）。失败表不可用时就地指数退避重试（1 秒起、封顶 30 秒，限频告警），避免 Kafka 缺省同步模式下消息被分区后续提交越过；停机取消时立即中止并返回错误，引擎不确认该消息（httpsqs 为至多一次语义，停机取消后消息无法保留）
- **失败记录内容列截断与报错**：`failed_jobs`（`job_args`/`payload`/`errors`）与 `failed_listeners`（`msg`/`failed_payload`/`failed_reason`）六个内容列改为 `gorm:"type:text"`（此前未声明列类型，MySQL 下默认 `varchar(256)`，长调用栈或原始消息在严格模式下落库报错、宽松模式下静默截断）
- **消费重放按来源引擎投递与锁占显式报错**：`failed:replay` 优先按失败记录的 `engine` 列构造生产者投递，存量无值时回退 `[consumer].engine`（此前恒读当下配置，切引擎后重放会投错总线）；`failed:replay`（两个目标）的命令级互斥锁被占用时改为返回错误（此前记告警后静默返回成功）
- **生产者引擎名大小写与空白归一**：`mqhelper.GetProducer` 与 `EngineProducer` 忽略引擎名大小写与首尾空白，与消费侧同口径（留空仍报未配置）
- **`lang:reload` 超时退出时锁残留**：解锁改用 `context.Background()`（此前沿用可能已被 `-cmd.timeout` 取消的命令 `ctx`，解锁必然失败并阻塞后续重载直至锁过期）
- **账号并发写回覆盖**：`modules/account/internal/dao.IUser` 删除整行 `Save`，登录审计（`last_login_at`/`last_login_ip`）、改密与管理端修改用户（改用 `UserChanges` 变更集）全部改为按列更新（此前整行保存会把读出时的旧封禁状态、旧密码或旧登录审计列写回，登录期间用户被硬删时还会重建用户行）
- **`user_roles.user_id` 索引缺失与迁移误删**：为 `user_roles.user_id` 新增普通索引（自动命名 `idx_user_roles_user_id`），并从 `modules/account/migrate.go` 遗留索引清理清单中移除该索引名（此前按用户查角色用不上 `(genre, user_id)` 组合索引，若仅加索引而不改清理清单会在每次启动时把刚建好的索引删掉）
- **开放面三方应用缓存实例逐请求重建**：`modules/account/internal/cache/open_app.go` 改为按 `(命名空间, 缓存管理器)` 进程内复用 `dbcache` 实例，消除请求热路径上的重复反射与 tracer 构造
- **启动期配置告警进不了文件日志**：`config.ParseConfig` / `global.ParseConfig` 改为返回告警列表，启动期在日志初始化完成后经 `config.LogWarnings` 输出到应用日志，与热重载走同一出口（此前解析先于日志初始化，启动期告警只输出到标准错误流）
- **被拒的 413 不进访问日志**：用户端、管理端与开放面三条基础链将访问日志件前移到请求体上限件之前，上限件拒绝 413 与请求体读取出错 400 时经 `AbortWithError` 记录原因（仅错误日志模式下同样可见）并置空请求体引用（防止超限体被访问日志读回）；新增 `httpserver.TraceAwareAccessLogger` 补回 `HttpContext` 结束 span 后的 `trace_id`/`span_id`
- **PostgreSQL 兼容缺陷三处**：种子管理员以固定主键 1 落库后调用 `database.AlignSequence` 对齐序列（此前 PostgreSQL 首启后经接口建首个用户撞主键返回 500）；`failedstore.ListFailures` 去掉 MySQL 反引号别名 ``consume_group AS `group` ``，改经字段 tag 映射（此前 PostgreSQL 上 `failed:list` 报语法错）；审计日志 `Save` 写入前对 `route`（191）、`ua`（256）、`body_digest`（512）做合法 UTF-8 清洗并按字符数截断（此前超长值或非法字节序列在 PostgreSQL 上导致整批审计丢批）
- **审计日志含 NUL 字节在 PostgreSQL 上整批丢弃**：`Save` 写入前对全部文本列剔除 NUL 字节（`\x00` 属合法 UTF-8，此前的 UTF-8 清洗保留它，PostgreSQL 文本列拒绝 0x00 并报 22021），并对 `account` 列同样清洗非法 UTF-8（请求路径 `%00`、登录 JSON 的 `\u0000` 均可触发）
- **HTTP 缓存专有 Redis 客户端停机不关闭**：缓存客户端按端口惰性建连、进程内复用，此前停机释放路径不关闭；现随 account 模块 `Release` 统一关闭并清空（`middleware.CloseHTTPCache`）
- **端口优雅关停超时可配置**（`[server].shutdown_timeout`，整数秒，缺省 10，不可热重载）：收到停机信号后每个端口等待在途请求排空的预算。此前写死 5 秒，高负载部署下优雅关停被 5 秒预算砍断会以退出码 1 结束进程，对 systemd/k8s 呈现为崩溃；现缺省由 5 秒提为 10 秒，且该值须小于全局关停预算（缺省 30 秒），高负载部署可按需调大
- **测试基建隔离与保真度**：依赖数据库的用例统一经生产迁移入口建表（新增 `testhelper.MigrateTablesForTest` 与 `SetupAuditTablesForTest`）；词条缓存用例改走 `SetupTestWithDB` 并补收尾 `TestMain`（修复空白 SQLite 下 `no such table: langs` 与派生库泄漏）；分块合并中途失败用例改用同名目录构造读取失败，CI 以 root 运行时不再跳过
- **redis 消息生产者遵守配置的库号与密码**：此前生产者恒连 DB 0 且不带认证（引擎的 `ProducerConfig.Password/DB` 字段不生效、装配层未透传连接选项），与按配置取库的消费引擎不同库——库号非零时消息**静默丢失**、设密码的 Redis 上生产者启动即失败。现经连接选项透传，生产与消费同库同认证（专项断言：库号与密码两维度）

### 升级注意

- 已存在非法角色值的账号不会被自动修正：升级后这类账号登录管理端返回 401、登录用户端返回 500。需人工处理——删除 `user_roles` 表中该账号角色值不在合法枚举内的行
- **配置告警**：升级后首次启动会告警并列出当前配置的未识别键（告警级别，不影响运行）——多为已退役的配置段，按提示清理即可；拼错的 `[modules.<name>]` 段名与未消费的嵌套键同样点名告警。启动期告警在日志初始化之后输出到应用日志，热重载时同口径
- 前端若用 iframe / embed 内嵌 `/storage` 下的文件做预览，升级后会被浏览器拒绝
- 分块上传的客户端须按零基编号发块
- 开放面启用幂等键时，带幂等键、请求体长度未知（chunked）的 1–10MiB 请求此前被幂等件以 413 拒绝，现在跳过幂等保护直接处理（请求体仍受 10MiB 上限约束）
- **`[app].env` 取值检查**：曾将 `[app].env` 设为 `dev`、`staging` 等自定义值或留空的部署，升级后会按生产形态处理——请更换出厂默认 `[app].secret` 并配置端口 CORS 白名单，或将非生产环境显式改为 `local`/`localhost`/`test`/`qa`
- **HTTP 缓存配置与隔离模式**：三端口 HTTP 缓存默认关闭，启用须显式设置 `enabled = true` 并逐条配置 `[[server.<port>.cache.rules]]` 白名单（开放面使用独立 `[server.openapi.cache]` 段；用户端/管理端公开路由须写 `scope = "public"`，开放面规则不支持 `scope = "public"`（启动报错）；三段均不支持热重载，改动需重启）。规则 `path` 为路由模板（gin FullPath）：目录隔离下带端口前缀（如 `/user/account/users/:id`），域名隔离下不含端口前缀（如 `/account/users/:id`，开放面默认即为域名隔离），切换目录/域名隔离模式时须同步调整
- **长耗时定时任务**：定时任务默认单轮超时 1 小时；合法耗时超过 1 小时的任务须在登记项声明 `Timeout`，或调整/关闭 `[job].timeout`（设 `0` 关闭，改后需重启）
- **关闭 `auto_migrate` 的存量库手工 DDL**：开启 `auto_migrate` 时启动会自动完成列变更与索引补齐；关闭 `auto_migrate` 的存量库须手工为 `failed_listeners` 新增 `engine` 列、为 `user_roles.user_id` 补建普通索引 `idx_user_roles_user_id`，存量 MySQL 库另须将 `failed_jobs`（`job_args`/`payload`/`errors`）与 `failed_listeners`（`msg`/`failed_payload`/`failed_reason`）六列由 `VARCHAR(256)` 改为 `TEXT`
- **PostgreSQL 部署约束**：最低支持 **PostgreSQL 14**（`updated_at` 触发器依赖 `CREATE OR REPLACE TRIGGER`）；账号等值比较在 MySQL 缺省排序规则下不区分大小写，在 PostgreSQL 与 SQLite3 上区分大小写，从 MySQL 迁移前须先排查仅大小写不同的重复账号；`updated_at` 触发器使用 `CURRENT_TIMESTAMP`（事务开始时间），同事务内连续更新不推进该列
- **`failed:replay` 互斥锁被占用时报错退出**：`failed:replay`（两个目标）的命令级互斥锁被另一实例占用时，由记告警后静默成功改为报错退出（退出码非零）——此前看似执行成功、实际未重放
- **访问日志增量记录**：访问日志件移到请求体上限件之前后，超限被拒的 413 与请求体读取失败的 400 会写入访问日志（`http_log_only_error = true` 时同样记录，不含请求体）
- **内部函数签名与市场模块同步**：`registry.AdminRoleCheck()` / `registry.AdminLoginGate()` 已删除，替换为 `AdminRoleChecks()` / `AdminLoginGates()`；`config.ParseConfig` / `global.ParseConfig` 增返回 `[]config.Warning` 告警列表；`modules/account/internal/dao.IUser` 删除 `Save` 并调整 `Update` 签名；`helper.AccessTokenTTL` 由常量改为函数；`middleware.HTTPCache` 删除，拆分为 `HTTPCacheForGuard` / `HTTPCacheForOpenAPI` / `HTTPCacheForPublic`；`failedstore.SaveListenerFailure` 对 `db == nil` 由返回 `nil` 改为返回 `ErrDBNil`。直接调用上述内部函数的自定义代码，以及市场模块同步时涉及的基线与测试文件，须一并适配
- **配置样例新增键**：`storage/config/config.example.toml` 与 `config.ci.toml` 新增 `[server.*.cache].default_ttl`、`[server.openapi.cache]`、`[app].access_token_ttl`、`[job].timeout` 键
- **消费者 `Handler` 与 `Handle` 互斥**：业务消费者改用 `registry.Consumer.Handler` 接入原生 `mq.IHandler` / `mq.DeadLetterHandler` 时，须清空同条登记项的 `Handle`，两者同时填写或同时留空会启动报错

## v0.5.1（2026-12-07）

全家族依赖修复版联动升级：`framework v0.5.2`、`pkg v0.15.0`、`mq v0.9.1`、`mq-redis v0.9.1`、`locker v0.2.1`（`mq-rabbit v0.9.2`/`mq-kafka v0.9.2`/`mq-httpsqs v0.9.1` 引擎按需接线时生效）。升版携带的家族修复对模板使用者的可感知面如下。

### 破坏性变更

- **RabbitMQ 生产端投递保证**（接线 rabbitmq 引擎时）：生产开启发布确认（默认 5s 超时可配 `ConfirmTimeout`）+ `mandatory=true`——发布到不存在或未绑定的目标从「静默成功、消息丢弃」变为**显式返回错误**；确认超时按通道故障处置——重建通道重试一次，持续失败才报错。依赖「尽力投递」旧语义的使用者需感知
- **MQ 引擎消费者注册参数校验收紧**（四引擎一致）：空队列名 / nil handler 的 `Register` 从「记日志后静默忽略、队列零消费者停摆」改为**返回错误**——曾依赖静默形态的装配代码会拿到此前被吞掉的错误
- **开放面/用户端 HTTP 缓存回放修复**：命中缓存回放响应时多值响应头不再折叠丢失（曾逐值覆盖只留末值）；未接线该特性的使用者无感知
- **令牌解析静默模式返回形态变化**（`jwt.ParseJWTUser`，pkg v0.15.0）：静默模式下用户信息解析失败从 `(nil, nil)` 改为返回**非 nil 零值 User**（ID 为零）——自行调用 `jwt.ParseJWTUser` 且按 `user == nil` 写守卫的代码需改判 `GetID() == 0`；非静默形态解析失败仍返回 `(nil, err)` 不变。模板内置调用点已联动适配，未自行调用者无感

### 依赖升版携带的修复

- MQ 停机可靠性：RabbitMQ 停机次序修正（处理完成消息的确认不再落在已关闭连接上——消除确定性重复投递一次；失败安置重投补节流）；Kafka 异步重试在停机/再均衡取消时不再提前耗尽安置（消息保留重投）
- 消费循环 panic 自愈后停机崩溃修复（RabbitMQ/Kafka 引擎曾因重复计数在重启轮收尾崩溃进程）
- 重试计数按「队列+消息」隔离（同名常量/重复文案不再跨队列串台提前耗尽）
- 分布式锁续期失败显式告警（曾静默丢弃——锁丢失无信号）；测试时序脆弱性根治
- 幂等键记录写入先行（窗口内同键重试回放首个响应而非重新执行业务）
- 事务嵌套保存点唯一命名与释放（曾两层嵌套回滚锚错位、部分回滚）；错误缓存命中还原原始错误码身份（曾一律折叠为缓存未命中）
- 指标注册回调并发安全（曾与请求热路径读数据竞争）；角色守卫闭包切片收敛（曾按请求数无界增长）

### 修复与改进（模板本体）

- 语言匹配器一次构建复用（错误翻译路径每调用重建匹配器的重复分配消除，热路径约百倍提速）
- 示例模块对齐脚手架生成口径（任务体迁 `internal/core`——照抄范本即得生成器同形态；README 与规则文档同步）
- HTTP 缓存用户判定守卫对齐依赖新契约（未登录不缓存语义等价收口，纵深防御）

### 配套要求

- mooth ≥ v0.9.0（示例模块树形态变化使生成器同形态基线推进至 v0.9.0）

## v0.5.0（2026-12-06）

覆盖 v0.3.0 以来全部变更（含 v0.4.0 未入账三 commit：OpenAPP 缓存全清扫、词条缓存清空点名语言全集、模块标记常量对拍安装器实名）。

### 破坏性变更

- **`facade.HasAnyRole` 未知角色名改 fail-secure**：返回 false + 告警（曾折叠为普通用户角色，跨模块消费方传自定义角色名时判定语义反转）
- **管理端 Modify 缺 `genres` 字段改参数错误**：曾静默清空该用户全部角色（数据丢失缺陷修复，非行为变更——原行为是 bug）
- **访问令牌面绑定**：stateless 形态下 access token 携带 `face` claim，双端 guard 校验面匹配——admin 端签发的 token 不再通过用户端口 guard；存量 token 一次性失效，重新登录即得新形态
- **语言全集收敛为 zh-CN / en-US 两语言**：zh-HK 词条数据清退（模板出厂只带两语言）；zh-HK 请求由 matcher 回退到 zh-CN 最近匹配词条。需要 zh-HK 的使用者在模块 `langs/` 目录自行加文件即可（语言发现是动态的，无需改代码）
- **crontab 定时任务表达式非法改启动报错**（曾静默缺失，批任务假成功）
- **生产环境出厂默认 secret 拦截**：`env=prod` 时携带 example 默认值 `secret` 启动即报错（fail-secure 防呆，不换即可伪造凭证）

### 新增

- 开放面签名自检响应密钥掩码（收尾 4 位可见+中间 `****`，自检对拍语义保留）；签名调试直出同款掩码
- Dockerfile 版本注入转义修正（曾 `$$` 语法错误使 docker build 整体不可用）+ 零 `$$` 语法守护 + `.dockerignore` 构建上下文瘦身
- `docker compose up -d` 一条命令起伴生 Redis（仓库自带 compose，服务本体仍本地跑 sqlite）
- 分布式 ID 生成器 `utils/idgen`（雪花算法；`[app].idgen_worker_id` 配置，上传文件名生成采用）
- 开放面幂等键面级件（`Idempotency-Key`，同键同指纹窗口内回放首次响应；401 与瞬时 5xx 不入缓存）
- 开放面签名新增 `Nonce` 必填参数与重放拒绝
- 登录限流 Redis 全局精确计数（多实例共享，键前缀分端口）
- 出站 HTTP 客户端封装 `pkg/http/xclient`（链路注入/出站指标/超时/重试预接线）
- 基础架构守护测试大幅扩充（Dockerfile 语法、出厂密钥锚钉、端口同步绑定、配置存量兼容、base64 尺寸上限等约 20 处新增守护）

### 修复

- 登录日志 DAO 构造补 `db` 字段（曾 `FirstByUser` 调用即 nil panic）
- HTTP 端口同步绑定（曾异步绑定：`listening` 日志先于实际绑定打出、端口测试竞态、绑定失败延到运行期上报路径）
- 启动中段失败（迁移/钩子/语言包）补资源释放（与命令路径对称，OTLP 缓冲 span flush、DB/Redis 释放）
- 配置监听回调改读本地落盘文件（曾远程 URL 在热重载时重下载——外部写本地文件即触发「事件→重下载→rename→新事件」自持循环）
- 消费运行器：引擎校验改注册表查询零构造（曾双重建连弃置一例）、在线标记日志取真值（曾恒 true）
- `failed:replay` 命令解锁换 `context.Background()`（防 `cmd.timeout` 取消后锁残留）
- 审计快照补 JSON 与键值两形态的 query 参数段（POST+query 混合请求的审计行曾丢 query 部分）
- 审计敏感键掩码词族扩充（pwd/privateKey/credential 等别名曾明文进 BodyDigest）
- 管理端 Base64 上传统一 `.jpg` 扩展名 + 解码尺寸上限 10MiB（防解压炸弹）
- nonce 查重器共享单例（内存降级形态跨路由组重放防线）
- 账号重复检查仅命中折叠「已存在」（连接故障误报「数据已存在」已修正）
- 种子管理员 ID 被占告警（配置的管理员从未创建时不再静默）
- 改密后清会话失败告警（不再无痕吞错）
- CORS matcher 按 origins 指纹缓存（零重复编译，满容量全清有界）
- 数据库 `CloseAll` 聚合全部连接关闭错误（曾只回第一条）
- `metrics` enabled 但双出口空配置时启动告警（曾静默零产出）
- 其余：Recovery 静默族带链路 ctx、Makefile 清理目标拼写、启动错误格式修正、文档版本引用对齐等

### 移除

- 未实现的 `[data.elasticsearch]` 配置段（从未生效；toml 未知段默认忽略，存量配置零影响）
- `[data.redis]` 池参数（idle/active/wait/connect_timeout）四键与 `[server.openapi.cache]` 段——全仓零消费，配置面诚实化（存量配置带旧键静默忽略）
- zh-HK 词条数据（4 文件 33 词条；可按需自行扩展）

### 配套要求

- mooth ≥ v0.8.3（两语言收敛、module_test 模板语义修正）
- 家族引擎：mq-kafka ≥ v0.9.1（sync 单次超时+循环自愈）、mq-rabbit ≥ v0.9.1（生产 span+循环自愈）
- Percona 5.6 环境 `table_definition_cache` ≥ 2000（DROP/CREATE VIEW 后 prepared statement 失效防线）

## v0.3.0（2026-12-05）

### 新增

- 热重载边界告警：`watch_config_enabled` 重载后不可热生效段（端口/isolation/会话键空间/链路/基础设施连接等构造期定型段）变更时告警「需重启」（曾静默半新半旧）；边界清单见 `docs/configuration.md`「热重载边界」节
- 三方应用缓存失效命令 `openapp:reload`（`open_apps` 表直改后即刻生效，替代最长 1h 的 TTL 等待）
- 四处新架构守护：isolation 登记表三向对拍、面级件权重序、MQ 驱动 import 单点、模块禁 import 端口运行器
- user/admin 端口运行器形状测试（探针可达+面级件消费）

### 修复
