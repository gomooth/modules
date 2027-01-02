# Changelog

本文件记录模板仓对外可见的变更，发版（tag）必附条目，破坏性变更显式标注。本文件不随 `mooth init` 进入你的项目；`mooth upgrade-template` 在升级报告里展示两版之间的增量，破坏性变更单列。

## v0.6.2（2027-01-02）

约定一致性收口版：数据层判定收口（唯一约束冲突判定统一走 framework `dberror`）与 Redis 访问收口（连接管理器按名取用，退役四个全局访问器）两条主线，同批并入登记区字典序守护、DAO 零值形态、分页换算 `pager.ParsePage`、`revive exported` 门禁、约定与规则增补（family-api skill 落地）与工具链 CVE 清零。含导出符号删除，**下游注意**见「变更」与「升级指引」两节。

### 变更

- **唯一约束冲突判定统一走 framework `dberror`（下游注意）**：account 模块 dao 包导出的 `IsUniqueConstraintErr`（按错误消息特征串小写匹配）删除——与 `framework/dberror.IsDuplicateEntry` 语义重复且更弱（依赖驱动错误文本，文本格式一变即失配，任何含 `23505` / `unique constraint` 的消息都会误判）；service 层改直连 `dberror.IsDuplicateEntry`，按驱动错误类型判定，`errors.As` 可穿透 `xerror` 包装链（MySQL / PostgreSQL / SQLite 实测）。**存量迁移：**下游直接调用过 `dao.IsUniqueConstraintErr` 的改用 `github.com/gomooth/framework/dberror` 的 `IsDuplicateEntry`。规则同步：`.claude/rules/repository-standard.md` dao 节补「零实体的通用能力直接 import 家族包现成件」、model 节补「方法一律值接收者」（`OIDCProvider.ShouldAutoCreateUser` 同步改值接收者）；机理见 `docs/notes.md`「常见陷阱」
- **Redis 访问收口连接管理器（下游注意）**：`global.RedisClient()` / `global.CacheRedisClient()` 两个函数访问器与 `global.SessionStoreClient` / `global.AdminSessionStoreClient` 两个会话变量退役（编译期断网，存量调用升级即红）；统一改经连接管理器按名取用 `global.Redis().Get(<连接名>)`——`RedisDefault` 主连接 / `RedisSessionUser`·`RedisSessionAdmin` 两端会话（DB10/11 键空间不变）/ `RedisCache` 缓存存储 / `[[data.redis.connects]]` 具名连接。未启用时 Get 返回 not found（fail-fast，等价旧访问器 disabled 报错语义）；重名注册（含与内置名撞名）启动报错，Ping 成功才入管理器。模板仓全仓调用点（业务与测试两侧）已迁移：会话访问收口进 `sessionUserClient()` / `sessionAdminClient()` helper（错误折算集中一处），测试注入改 `Register` + `t.Cleanup` 里 `Unregister`
- **模块连接名平台 helper 与多用途 Redis 连接（零 breaking）**：`config.ModuleDBConnect(module)` 取 `[modules.<module>].db_connect`（缺省 platform）、`config.ModuleRedisConnect(module)` 取 `[modules.<module>].redis_connect`（缺省 default）；新增可选段 `[[data.redis.connects]]` 声明模块专用具名连接（键形态与单连接键一致），现有单连接配置零改动
- **登记区字典序守护（下游注意）**：带前插锚的登记区条目（面/任务/命令/消费者登记、topics 词汇表与 producer 发送函数、具名迁移）全仓按字典序巡检——乱序、锚后再现条目、条目形态漂移即红；存量登记区已按字典序重排；mooth `new-module --faces` 面发射改按面名字典序（v0.15.1，用户参数序不再决定发射序），生成的多面骨架对守护开局即绿。同版补**重复键判红**：相邻等键即红（严格字典序对相邻等键失明）；消费者区键取 `Topic+处理器`（`Handle` 或原生 `Handler` 字段——同 Topic 异处理器扇出不红、同 Topic 同处理器才是重复，`Handle` 为闭包时键在首个参数逗号处截断，扇出请用具名 handler）；面区同一挂载目标即使端口常量不同也判红（一面一挂载）。mooth v0.15.2 登记撞键改报错（`ErrDuplicateKey` 点名键与行号、不落盘）不再复插——下游手改过的登记若幂等标记失配而键相同，重跑 add-* 会报撞键，核对后重跑
- **DAO 零值形态**：`NewXxx()` 取连接或构造 searcher 失败时返回零值 DAO（结构体零值、字段为 nil），方法开头判对应字段 nil 返回带模块名的连接不可达错误——查询方法判 `searcher`、直写方法判 `db`/`dao`，不再潜伏 nil 解引用；account / audit 两模块 dao 已改（audit 查询面同批迁 `dbrepo` searcher），mooth `gen-repo` 生成基线同步（v0.15.1）
- **分页换算统一 `pager.ParsePage`**：page/pageSize 请求形态的换算（缺省值与 maxPage/maxSize 越界收敛）统一走 framework `pager.ParsePage(page, size, maxPage, maxSize)` 返回 offset/limit，越界哨兵映射业务码；Start/Limit 请求形态直接 `dbquery.WithOffsetPage(start, limit)`
- **lint 启用 `revive exported`（下游注意）**：revive 仅启用 exported 规则、限跨包可见路径——`(^|/)internal/`、`(^|/)testhelper/` 与 `*_test.go` 按路径豁免（其余 linter 不受影响）；跨包可见导出符号须带文档注释且首词与标识符同名
- **约定与规则增补**：`.claude/rules/coding-standard.md` 落注释标记约定（`// SECTION:` 分组标题与前插锚/后插锚）与「家族优先」；ecode 词条「message 自述用途、变量不附加逐码注释」；`.claude/skills/family-api/` 落地（framework / pkg / mq / utils / xerror / locker 能力索引与陷阱清单，签名 `go doc` 现查）；dbquery 篇补游标排序双写陷阱
- **依赖与工具链**：framework v0.5.8（新增 `pager.ParsePage`、`redismanager`）、mooth v0.15.2（生成 dao 零值形态、面发射字典序、锚空行与 DBName 骨架对齐模板；登记撞键拒绝；mooth 仓自身测试超时下限撤除、全量经 Makefile 显式 `-timeout 30m`）；toolchain go1.27.5、`golang.org/x/net` v0.64.0 等 bump，GO-2026-7052 / 7051 / 7049 / 7039 / 7038 / 7037 清零

### 升级指引

1. **四访问器退役的改法**：主连接 `client, err := global.Redis().Get(global.RedisDefault)`；缓存存储 `Get(global.RedisCache)`（分库部署下勿取主连接——tag 键族扫删会扫错库静默空转）；两端会话 `Get(global.RedisSessionUser)` / `Get(global.RedisSessionAdmin)`。会话相关 nil-check 与错误折算收口进模块 helper（先例 `modules/account/internal/helper/session_store.go`）；测试里的变量注入改 `require.NoError(t, global.Redis().Register(<连接名>, client))` 并在 `t.Cleanup` 里 `Unregister` 复位。`session_mode=stateful` 的验签守卫在挂载期 fail-fast（会话连接未装配时启动即报，非请求期）。
2. **多用途连接（可选）**：模块需要独立 Redis 键空间时，`[[data.redis.connects]]` 声明具名连接（`name` + 键形态同单连接键）+ 模块段 `redis_connect = "<名>"`；不配置即回落上级单连接键，现有配置完全不动。
3. **`revive exported` 门禁**：只守跨包可见 API——平台 `internal/` 子树、`testhelper/` 与测试文件已按路径豁免；下游自有代码仅新增跨包可见符号时需补文档注释（首词与标识符同名），存量未导出代码不受影响。
4. **依赖要求**：framework ≥ v0.5.8、mooth ≥ v0.15.2——mooth 生成基线已对齐本批约定（dao 零值形态、面发射字典序、登记撞键拒绝），旧版 mooth 生成的形态与本批规则示例不一致，升级 mooth 后重新生成或按 `.claude/rules/` 手改存量。

## v0.6.1（2027-01-01）

测试/静态检查缺省增量与依赖授权闸门版：`make test` / `make lint` 缺省增量（未改包回放缓存、lint 只分析变更包），全量闸门显式命名 `test-full` / `lint-full`；新增依赖授权闸门 `make license-check`（经 mooth 钉版实现，pre-commit 与 gate 接入，fail-closed、出口 `.mooth/license-allowlist` 显式登记）。同版并入：构建缓存与测试产物卫生（源自多 worktree 开发与小盘机器的实测回报——模板自带资源协调器一处实现、所有克隆仓受益）、facade 契约形状守护按模块泛化（对克隆仓扩展安全）、SSE 事件流助手落家族包 `pkg/http/sse` 并留 example 范本端点、云日志接入两条路径（缺省全关）、事务经 ctx 携带 `database.WithTx`、自助路由与 RESTFul 豁免登记位读侧无锁快照。无 API 破坏性变更；**下游注意**见「变更」节。

### 变更

- **测试二进制缓存迁出仓库（下游注意）**：make 各档与 pre-commit 的测试产物从 `<仓根>/.dist/testbin` 迁到用户缓存目录 `go-testbin/<模块键>/`（macOS `~/Library/Caches`、Linux `~/.cache`）——同一仓的多棵 worktree 共享一套（同源包跳过链接），两棵树并发时后到者落本树私有子目录；首次启动自动清理旧位置；模块目录带身份标记，仓库搬家 / 重新 clone / 删除后由兄弟仓的协调器回收旧模块目录，某树先落私有后拿到共享锁时也立即回收自己的冗余私有副本。`make clean` 经新增的 `--clean` 仍连带清本模块全部测试产物（产物不在 `.dist` 下，`rm -rf` 不再顺带释放）；清理超龄缺省 **30 天 → 5 天**；摘要 `testbin=` 词表由 `on|busy|off` 改为 `shared|private|off`
- **构建与测试统一 `-trimpath`（下游注意）**：Makefile 导出 `GOFLAGS`（追加不覆盖），协调器给 `go test` 注入 `-o` 时一并注入——多 worktree / 多份检出共享同一套 GOCACHE 编译归档。panic 栈、测试失败输出与 `runtime.Caller` 的文件路径为模块相对路径（`server-api/...`）。**存量迁移：测试里按 `runtime.Caller` 文件路径推仓根的写法改 cwd 相对或 `testhelper.FindProjectRoot()`**（升级后若有用例报 `open server-api/storage/...: no such file` 即此因）；`testhelper` 配置查找退役「测试文件相对路径」第三顺位（`-trimpath` 下不可用且 `go test` 下实际不可达）
- **编译残留判定窗口（下游注意）**：机器上没有 `go` / `compile` / `link` 进程（当前 uid、排除协调器自身的 `go run` 祖先）时，`$TMPDIR/go-build*` 的超龄线从 2 小时放宽到 1 分钟——多路并行被一次性中止后留下的残留，下次启动即回收
- **facade 契约形状守护按模块泛化（下游注意）**：`internal/archtest/facade_shape_test.go` 从只扫 account 改为扫全部模块的 `facade.go`，两层规则——**结构协议**（恰一行 `fwmod.IFacade` 嵌入、单例出口 `var Facade IFacade = &facade{}`）对全部模块生效，脚手架产出的门面天然合规；**签名冻结按模块登记**（`facadeFrozen`：模块名 → 方法名 → 签名串，查签名漂移 / 未登记方法 / 段内死条目），模板自带模块（account / audit）的冻结段随模板下发。克隆仓自有模块**默认不冻结、不登记不红**（日志列「未冻结门面」并指路）；需要冻结时在 `internal/archtest/facade_frozen_local_test.go`（升级不触碰的自有文件）的 `init()` 里 `freezeFacade("<模块>", map[string]string{...})` 登记。模板维护仓内所有模板门面须入表、表无残留，`FACADE_STRICT_GUARD=1|0` 可强制开/关严格度（缺省按 git remote 判模板仓）。**存量迁移**：此前手工追加进 `facadeFrozen` 的条目（只扫 account 时不生效）在升级时须 `--merge` 取上游版后按需在本地文件重新登记；市场模块自带的 facade 出口同样默认不冻结
- **framework v0.5.7：控制台日志器尊重 `format`（下游注意）**：控制台输出此前硬编码文本行、无视 `format` 选项——现与文件日志同格式（`json` 即 JSON 行，其余文本），为 `stdout_only` 容器形态的 JSON 输出铺路。存量 `std_print = true` + `format = "json"` 的部署升级后，控制台输出由文本行变 JSON 行——按控制台行做文本解析的采集侧同步适配
- **`make test` / `make lint` 缺省增量、全量闸门显式命名 `-full`（下游注意）**：迭代口径翻转——`make test` 未改包回放 go 测试缓存（`(cached)` 为正常命中）、`make lint` 只分析相对 HEAD 有变更的包（对比分支 `LINT_BASE=<分支>`）；全量闸门为 `make test-full`（`-count=1` 禁缓存——提交前、收口、终审、PG 档）与 `make lint-full`（pre-commit / CI gate 同款）；`make test-dev` 退役（语义并入 `make test`）。`make gate` 口径为 `fmt-check → lint-full → license-check → 单测档闸门态`，pre-commit lint 步改全量。**存量迁移**：脚本或文档若引用「闸门态 `make test`」改为 `make test-full`（守护测试：`TestMakefileGateContract`）；读 git 索引的守护测试依赖 `-count=1`，只有闸门口径禁缓存

### 新增

- **`testrun --clean` 一键清扫**：清本模块全部测试二进制缓存（跳过被存活进程持锁的目录）；无 go 进程时一并清编译残留（近 1 分钟内有动静的目录保留——含协调器自身 `go run` 父进程的编译现场），有 go 进程则打印原因跳过（退出码仍 0）。`make clean` 已接入
- **GOCACHE 预算式修剪**：`TESTRUN_GOCACHE_MAX_GB`（GB，缺省 16，0 关闭）——协调器启动时缓存超预算即按最久未用删除数据文件到预算的 75%（近 10 分钟触碰过的保留，`-a` 索引交给 Go 自带修剪）；体积测量按「可用比低于 10% 或距上次测量超过 6 小时」门控（戳落槽位目录）；既有的「可用比低于 5% → 删 48h 未触碰 → 仍低则 `go clean -cache`」降为兜底。`--check` 新增打印：编译残留个数与体积、GOCACHE 体积与预算
- **Dockerfile 构建补 `-trimpath`**：镜像内产物与 `make build` 对齐
- **SSE 事件流助手（`pkg/http/sse`）与 example 管理端面范本端点**：写头 `SetHeaders`（四头，首字节之前）、续传游标 `Cursor`（`Last-Event-ID` 优先、回落 `after`）、帧写出 `WriteEvent` / `WriteEventID` / `WriteComment`（`io.Writer` 口径，service 层可直写；单次写出 + 冲刷；`data` 多行按规范拆行，空 `data` 与含换行字段报错）一份实现、全家族可用；`GET /admin/example/stream/demo` 演示内容协商豁免登记、参数校验先于写头、`end` 帧收口、客户端断开安静收口——约定见 `docs/notes.md`「SSE 事件流端点」
- **`[app.log]` 新键 `stdout_only`（只写控制台）**：`true` 时只写控制台、不创建日志目录与文件，`std_print` 此时无意义；与 `format = "json"` 搭配即容器 + 采集器形态——k8s 的 stdout 采集选 JSON 解析模式即可零代码上云（守护测试：`TestLoggerNewStdoutOnlyCreatesNoDir`）
- **`[app.log.ship]` 进程内 OTLP/HTTP 直写云端日志（缺省关）**：slog 记录经 slog→OTel 桥接的日志管道直推云厂商 OTLP/HTTP 接入点——`endpoint` 无前缀取 HTTPS（`http://` 前缀走明文，与 `[app.trace].otlp_endpoint` 无前缀明文相反）、带 URL 路径时整串作 URL；`level` 独立控量（空 = 同本地级别）、`headers` 携带鉴权与目标标识（密钥经变量引用注入，勿用 `${VAR:?}`）；上报经有界队列（缺省 2048、满丢最旧），导出失败退避重试有界、其 `otel error` 行只落本地不再入上云队列（故障期不自激、不挤占队列）；日志器就位前的早期输出不走 ship（启动 panic 只见 stderr；日志器就位后、ship 挂件挂上前的配置/装配告警只进本地输出——`stdout_only` 形态落控制台），ship 挂件晚挂载扇出、停机先摘挂件再 flush 尾批；ship 开启而 `[app.trace]` 关闭时启动告警（记录无 trace 字段）；整段不热重载，改动需重启。腾讯云 CLS 直传配方、阿里云 SLS 经 Collector 一跳与「采集器 / 直写二选一」见 `docs/deployment.md`「云日志接入」，键语义见 `docs/configuration.md`「日志」
- **otel SDK 导入边界守护**：`internal/archtest` 新增守护——OpenTelemetry SDK 只进 `internal/telemetry`，其余包 import 即红（守护测试：`TestOTelSDKOnlyInTelemetry`）
- **依赖授权闸门 `make license-check`（缺省启用）**：扫构建图内依赖模块的根 LICENSE，须在白名单内——识别不在白名单 / 全未识别 / 无 LICENSE 文件一律拒绝（fail-closed），唯一出口为项目文件 `.mooth/license-allowlist` 的显式登记（「模块路径: 说明」行）或追加白名单 id（裸 SPDX id 行；默认集内置 MIT / Apache-2.0 / BSD-2-Clause / BSD-3-Clause / ISC / MPL-2.0 / 0BSD，演进随 mooth 发版）。实现单点在 mooth、与 `mooth doctor` 的 licenses 检查项同源；Makefile 以 `MMOOTH ?= go run github.com/gomooth/mooth@<钉版>` 调用（版本单点 `MOOTH_VERSION`，升级只改这里；`MMOOTH` 可覆盖为本地二进制做开发期预验）。pre-commit 在 staged 含 go.mod 时触发（挂在 `.go` 过滤之前——纯依赖升级的提交没有 `.go` 变更，否则逃过全部检查）、`make gate` 前置步。识别为内容签名匹配（归一化全文本扫描，`LICENSE` / `License` / `COPYING` 等拼写与大小写、双许可多文件任一命中即过）
- **事务经 ctx 携带 `database.WithTx` / `TxFromContext`**：跨多次 DAO 写入的原子化——service 层 `WithTx(ctx, "<连接名>", fn)` 开事务，ctx 向下携带，DAO 经私有 `conn(ctx)` 认领：同名加入（嵌套不重开、内层错误随外层回滚）、异名报配置错误交人工裁决、无事务走连接池；事务与连接名成对存放，不同 `db_connect` 的模块不会误入他人事务。facade 只读契约不变。模式见 `.claude/rules/repository-standard.md`「事务」节，机制见 `docs/architecture.md`「事务经 ctx 携带」（守护测试：`TestWithTx_RollsBackAllWrites`、`TestWithTx_NestedJoinsSameName`、`TestWithTx_UnknownConnectionDoesNotRunFn`）
- **具名迁移 Checksum 与存量账本兼容回归钉**：存量部署 `schema_migrations` 行的 Checksum 为空（列引入之前应用）时，登记项补填非空不构成「内容已变」——按名判已应用静默跳过，只有两侧都非空且不等才报错（守护测试：`TestNamedMigrationsCompatibleWithLegacyLedger`）

### 性能

- **自助路由与 RESTFul 豁免登记位读侧无锁快照**：`registry.SelfServiceRoutes` / `RESTFulIgnores` 是权限件每请求热路径——从「锁 + 逐元素拷贝副本」改为 `atomic.Pointer` 不可变快照（写侧持锁重建、读侧零锁零分配）；契约收窄为「返回登记表的不可变快照，调用方不得改写」（原「返回副本」契约本无改写依赖方）（守护测试：`TestSelfServiceRoutesReadLockFree`、`TestRESTFulIgnoresReadLockFree`、`TestSelfServiceRoutesConcurrentRegisterAndRead`）

### 文档

- `docs/notes.md`「常见陷阱」新增 trimpath 条（定位仓根一律 cwd 相对或 `FindProjectRoot`；不走 make 的直跑会多一套 GOCACHE 条目——有意接受）；测试约定「运行测试」同步协调器的新落位、旗标与环境变量与四档口径
- `docs/notes.md` 新增「SSE 事件流端点」节（五条约定锚到范本端点用例）；`docs/deployment.md` 反代示例补事件流 location 关缓冲提示；`docs/architecture.md` 补 facade 形状守护的登记制、「不入链的协议性叶子助手下沉 `pkg/http`」落点与「事务经 ctx 携带」节
- `docs/configuration.md` 新增「日志」节：`[app.log]` 与 `[app.log.ship]` 键表、热重载边界、变量引用纪律、丢弃/重试语义与 trace 关闭告警
- `docs/deployment.md` 新增「云日志接入」节：采集器路径 A 与进程内直写路径 B（腾讯云 CLS 直传配方、阿里云 SLS 经 Collector Contrib 一跳）、二选一口径，生产清单补云日志一项
- 数据库设计规则新增「时间列一列一义」：`updated_at` 只承载行内容最后修改时间；其余时间语义（如配置变更时刻）按自身语义命名独立列承载（迁移回填 `= updated_at`）——PG 触发器 `gorm_set_updated_at` 下以 `updated_at` 兼任「配置变化时间」的写法只在 PG 档红，机理与识别特征见 `docs/notes.md`「常见陷阱」

### 配套要求

- pkg ≥ v0.15.5（`http/sse`；随波升级 framework 至 v0.5.7）；mq / mq-redis ≥ v0.9.3（补 LICENSE——`license-check` 判定需要）；mooth ≥ v0.15.0（`license-check` 子命令与 dao 骨架 conn(ctx)与 doctor licenses 检查项；gate / pre-commit 的授权步经 `go run github.com/gomooth/mooth@<钉版>`，模块代理收录延迟时 `GOPROXY=direct GONOSUMDB=github.com/gomooth`）

## v0.6.0（2026-12-23）

发版路径闭合与 CI 单测化版：模板质量门收敛为一条链——`make fmt-check` 格式检查单点、`make gate` 统一门（格式 → 静态检查 → 单测档，与 CI gate job 及 pre-commit 同构三步）、`.githooks/pre-push` 秒级格式门（push 是 tag 的必经前置），配套 mooth v0.13.0 `release-template` 在模板仓根跑发版前九步校验链、只打本地附注 tag；CI 流水线同步收敛为只跑单测档、零 service。无 API 破坏性变更；**CI 行为变更单列见下**。

### 变更

- **CI 流水线只跑单测档（下游注意）**：依赖设施的 `test` / `test:postgres` 两 job 退役——`stages` 收敛为 `[gate, build]`，流水线零 service（redis 与 PostgreSQL 容器不再进 CI）；全量与方言档（sqlite / PostgreSQL）回归由本地 `make test`（PG 档经 `PG_TEST_DSN`）覆盖，口径不变。gate job 的 script 收敛为 `go install goimports` + `make gate`——fmt/import 检查与单测命令不再手写于 CI，口径全部收进 Makefile（fmt-check → lint → 单测档闸门态 `-count=1`），与 `.githooks/pre-commit` 同构三步。**存量迁移：照抄模板 `.gitlab-ci.yml` 形态的项目自行同步**——直接沿用自带文件的升级即得，无需动作（守护测试：`TestCIGateCallsMakeGate`）

### 新增

- **`make fmt-check` 格式检查门**：goimports 只检查零写盘，文件集与 `make fmt` 同源（`git ls-files -co --exclude-standard -- '*.go'`——忽略路径不进，依赖缓存落项目内不被误扫）；输出即不合规范的文件清单、非空即失败。格式门单点：CI gate、pre-push、`make gate` 三方共用这一个口径
- **`make gate` 统一门**：三步（`fmt-check` → `lint` → 单测档闸门态 `-count=1`）与 CI gate job 同构，发版前必跑；单测步带 `-count=1` 禁用结果缓存——读 git 索引的守护测试（如 `TestOnlyExampleConfigTracked`）索引状态不在测试缓存键内，放行缓存即回放旧结果；开发态带缓存的 `test-short` 不作门禁（守护测试：`TestMakefileGateContract`）
- **`.githooks/pre-push` 秒级格式门**：push 是打 tag 的必经前置——发版路径的最后一道；只跑 `fmt-check`（lint 与单测档由 pre-commit / `make gate` 覆盖），未装 goimports 时报错并给安装命令，`git push --no-verify` 可跳过；`make hooks` 一次性同时启用 pre-commit 三步与 pre-push（守护测试：`TestPrePushHookChecksFormat`）
- **`make build` 未启用本地闸提示**：`core.hooksPath` 未设时构建打一行提示（一次性启用：`make hooks`）——本地闸是 opt-in，不启用不影响构建
- **配套 mooth v0.13.0 `release-template`**：在模板仓根执行的发版前校验链，九步全过才放行——模板仓形态 → 工作树干净 → 与上游同步 → 版本推导 → 变更记录对齐 → 目标 tag 本地远端均不存在 → 公开仓卫生 → 统一门 `make gate` → 确有变更；`--dry-run` 预演零写盘（仅 `git fetch` 对拍上游），实发通过后只打本地附注 tag（首行 `Release vX.Y.Z`、正文取变更记录首节标题）——不代推送、不写 CHANGELOG、不提交；`--bump patch|minor|major` 按变更分级自动推导目标版本（与 `--version` 互斥，首个版本必须显式 `--version`）。模板侧 mooth 技能与平台命令清单同步；四步发版流程见 `docs/deployment.md`「版本管理」

### 修复

- **v0.5.10 随行测试文件的 doc comment 不合 gofmt**：v0.5.10 变更随行的迁移幂等守护用例（`modules/account/migrate_idempotent_test.go`）有一处 doc comment 续行写成 `//（`——双斜杠后缺空格、`make fmt-check` 报出；已规范化，升级即得修正

### 文档

- **sqlite 时间参数的升级迁移提示**：`docs/notes.md`「sqlite 时间过滤参数须过方言适配」条目补升级句——升级到 v0.5.9+ 后，曾自写 sqlite 时间参数格式化（如 DAO 包内私有时间布局常量）的统一改走 `database.TimeArg`；排查时注意被其他失败盖住的漏迁点（先例：下游 release DAO 两处被视图错误盖住、修视图后才暴露）
- **发版流程四步**：`docs/deployment.md`「版本管理」由手打 tag 两行改写为固定四步——① CHANGELOG「未发布」节转版本节、作为独立提交随功能合入 main ② `mooth release-template --version X.Y.Z --dry-run` 预演九步校验链 ③ 实发同链再跑一遍、通过后打本地附注 tag ④ `git push origin main && git push origin vX.Y.Z`（分支与 tag 两笔）；mooth 不代推送

## v0.5.10（2026-12-23）

两项修复源自下游项目升级 v0.5.9 后的实测回报：模板自带测试基建的两用例在 PostgreSQL 档必红，以及 sqlite 方言二次迁移重建表撞依赖视图。无 API 破坏性变更；framework 连带升级。

### 修复

- **测试基建两用例在 PostgreSQL 档必红（下游注意）**：`testhelper` 包的 `TestIsolationCoversMQRedis` 与 `TestSetupIgnoresDotenvNextToConfig` 在 `PG_TEST_DSN` 注入下必红（前者桩位改 DSN 未同步驱动、后者夹具无 platform 连接），本地 sqlite 档绿、只在 PG 档暴露；下游 PG 档全量的「testhelper 包红」自此消失。测试约定补一条：自造夹具的轻档用例须清 `PG_TEST_DSN`、桩位改写连接时驱动与 DSN 成对置位。
- **sqlite 方言二次迁移重建表（下游注意）**：framework v0.5.5 起 sqlite 方言的 `ColumnTypes` 把列长度落到驱动按首行存储类回推，表有数据后对映射为 text 的 string 列判出「长度变了」的假差异 → `AlterColumn` → 整表重建；表上若有依赖视图（如 account 的 `vw_users`），重建期 `DROP TABLE` 后视图悬空、`RENAME` 报 `error in view …no such table`，迁移失败。表现为 sqlite 全量档多包同签名失败、PG 与 `-short` 档不触发。升级后 sqlite 全量档回绿，无需动作。
- **重建表不再撞依赖视图**：sqlite 方言的整表重建（AlterColumn / DropColumn / 约束增删）去掉 `ALTER TABLE … RENAME`，改按原名重建再拷回——依赖视图在重建后自然恢复有效；注意视图若引用被删的列，迁移本身成功、视图在查询时报错（迁后重建视图即可，account 的 `vw_users` 已如此）

### 配套

- framework v0.5.6：sqlite 方言 `ColumnTypes` 列长度只认声明类型；`recreateTable` 按原名重建、不撞依赖视图；同族依赖对齐 utils v0.3.1（本仓 go.mod 本就在 v0.3.1，无感知）
- account 迁移幂等守护用例 `TestMigrateIdempotentWithData`（sqlite 专属）：表有数据时二次迁移断言全部建表语句逐字不变、`schema_version` 增量不超视图重建底噪（抓「重建产物与原表逐字相同」的静默重建——DDL 比对对其无效），依赖视图仍可查；PG 档注入下按生效驱动跳过——framework 回归从此在模板树可见

## v0.5.9（2026-12-20）

golangci-lint 正式成为门禁：本地 pre-commit 与 CI gate 同构三步硬拦（goimports → golangci-lint → 单测档），lint 顶替原 `go vet` 步。工具不再依赖官方 Docker 镜像，改经 `go run` 以项目自身的 Go 构建（官方镜像的 Go 版本低于本仓 `go.mod` 的 go 指令——历史分诊期 job 只有 typecheck 噪音、从未产出真实结论的根因）；版本在 Makefile `GOLANGCI_VERSION` 单点（当前 v2.15.0），升版本只改一处。测试运行资源协调器的 `-p` 注入扩到编译类子命令，mooth 的收尾编译自检自此经它启动。无 API 破坏性变更；**CI 行为变更单列见下**。首次运行 `make lint` 需网络拉取并编译 golangci-lint（分钟级），之后热跑约 10 秒。同批并入测试链提速与 sqlite 去 CGO 两件事：测试二进制落稳定路径缓存并 strip、架构守护的 import 图一次加载，单测档重跑约 60 s → 约 24 s（实测自一台整体偏慢的高负载机器；随缓存温度与机器状态波动）；全量档重跑约 87 s → 约 70 s；sqlite 方言换纯 Go 实现，CGO 自构建、测试到镜像整条链消失（约束错误消息文本形态变化见「变更」节）。同版并入一批鉴权与平台能力修缮及发版纪律工具化（源自下游项目实践）：refresh 并发轮换互斥提前、流式端点内容协商豁免登记口、时间区间解析收敛、LIKE 转义单点、领域审计检索/导出面、平台缺陷登记机制、CHANGELOG 转版本节/发版说明抽取/公开仓卫生检查三脚本等，条目见各节。

### 破坏性变更

- **CI 流水线翻阻断（下游注意）**：原 `golangci` 分诊期 job 退役（`allow_failure` 报告不阻断），lint 并入 gate 与 pre-commit 同为硬闸、不设豁免（不用 nolint / exclude / 增量模式）。**存量迁移：升级后先本地跑 `make lint` 清掉自己项目的存量发现（模板自带代码已零发现），再合并**——否则你的流水线会在自己的存量上变红。
- **操作审计检索的时间区间语义收紧（下游注意）**：`GET /admin/audit/audits` 的 `start` 晚于 `end` 时从此前返回 200 空列表改为报 10001（`shared/timerange.CheckOrder` 统一口径）；`end` 为 date-only（`2026-12-20` 形态）时上界从「当日 23:59:59 闭区间」改为「次日零点开边界」——亚秒行（23:59:59.5）不再漏检，带时刻 / RFC3339 写法保持闭区间不变。按「倒序区间返回空列表」或「date-only end 不含亚秒行」旧语义写断言的调用方随本次调整。
- **操作审计检索的分页缺省（下游注意）**：`page` 省略或为 0 时从此前报 10001 改为缺省按第 1 页，负数与超上限仍报 10001——按「缺 page 必须显式传」旧契约写断言的调用方随本次调整。
- **管理端用户列表的账号模糊过滤改字面匹配（下游注意）**：`GET /admin/account/users` 的 `account` 参数此前未转义 LIKE 通配符（含 `%`/`_` 的取值即全表通配），现经 `database.EscapeLike` 转义按字面匹配——存量调用若依赖「传 `%` 做全表」的行为改为不传该参数；关键字 `keyword` 检索本就字面匹配、不受影响。
- **`[modules.account]` 段改为声明式结构体解码（下游注意）**：account 模块登记了私有配置结构体（`[modules.account.oidc]`，模块内声明式配置首例），段内未声明的键（拼错、退役键、下游自加键）解析时与平台段同一通道告警点名，且不再收进 `config.Current().Modules["account"].Extras`——曾在 `[modules.account]` 下自写键并经 `Extras` 读取的下游须把键迁到自有模块段；`db_connect` 平台键行为不变（守护测试：`TestOIDCEnabledReadsDeclaredConfig`）。

### 新增

- **`make lint` 静态检查门禁**：根级 `.golangci.yml` 钉死五件 linter（errcheck / govet / ineffassign / staticcheck / unused，显式列举——升 golangci-lint 默认集变化不漂移），输出不截断（`max-issues-per-linter` / `max-same-issues` 归零，一次看全）；pre-commit 本地闸与 CI gate job 同步接入，`go vet` 步退役（govet 是 `go vet` 默认分析器超集，并存纯冗余）——CI `gate:windows` 交叉编译门的裸 `go vet` 保留
- **CI gate 构建缓存**：`GOCACHE` / `GOMODCACHE` / golangci-lint 自身分析缓存（`GOLANGCI_LINT_CACHE`）落 `.dist/`（已 gitignore、dockerignore、守护测试遍历跳过）经 GitLab cache 复用，键取 `go.sum` + `Makefile`——新键首跑重建（编译 golangci-lint 分钟级），命中后 lint 步回到秒级；gate 的 fmt/import 步随之改为只扫入库文件（`git ls-files -- '*.go'`——`gofmt -l .` / `goimports -l .` 不跳过点目录，缓存目录进项目树后会把依赖源码扫出来）
- **资源协调器的 `-p` 注入扩到 `go build` / `go vet`**：`testhelper/testrun` 此前只给 `go test` 注入并行度，其余命令只登记槽位、原样透传；现编译类子命令（`test` / `build` / `vet`）一律按活跃路数均分后注入 `-p`（已显式给出 `-p` 仍不重复注入；`go mod` / `go run` 等非编译类子命令与非 go 命令照旧透传）。配套 mooth v0.12.5：生成/升级命令的收尾编译自检与市场仓全量验证在项目自带协调器时经它启动——mooth 那一路既被并发的 `make test` 看见、自己也受限，多路并行不再各按满核跑
- **流式与下载端点的内容协商豁免登记口**：`registry.RegisterRESTFulIgnore(port, method, fullPath)` 供模块面壳挂载相位（adminapi/main.go，配置解析后）登记 SSE / 下载 / 浏览器直连类非 RESTful 协议端点（Accept 不在 application/json 族白名单的），鉴权守卫链请求期读表放行、未登记路由照常内容协商拦截——平台模块不再需要知晓业务模块的流式路由（`pkg` 的 `RESTFulWithIgnores` 既有能力的登记口化）；读取契约与自助路由登记位同构（请求期读取、不在守卫构造期快照）
- **`shared/timerange` 时间区间参数解析**：`ParseStart` / `ParseEnd` / `CheckOrder` 三函数统一「三格式本地时区解析 + date-only end 含当日语义（次日零点开边界）+ 区间先后校验」口径，错误统一业务码 10001——操作审计检索改接，后续时间区间消费方复用
- **`database.TimeArg` 时间比较参数方言适配**：sqlite 驱动把 `time.Time` 按值自身偏移落 TEXT，参数与行偏移不一致（调用方给 UTC 时刻即如此）即退化为跨偏移字符串比较、日界附近漏检——sqlite 形态下把参数格式化成与落盘一致的文本；MySQL / PostgreSQL 参数仍传 `time.Time`。方言落盘形态的守护探针与 notes.md 差异条目同批落地
- **`testhelper` 平台缺陷登记表**：`PlatformDefects` 登记模板仓既有、不在本仓修的测试缺陷（`SkipPlatformDefect(t, id)` 仅 CI 跳过、本地照常跑让缺陷可见；未登记 id panic；跳过信息含摘要与模板侧引用）——下游项目应对模板缺陷的结构化通道，模板自身出厂零条目
- **`auth.Service.IssueForUser` 免密签发入口**：登录尾段（软单端清理 + 签发 + 登录副作用）抽为独立方法，闸校验由调用方负责——第三方登录链（OIDC 等）复用同一签发路径的扩展点
- **`UserBrief` 契约补 `State` 字段**：跨模块只读简要信息携带账号状态原值，消费方（通知收件人过滤等）不再回查
- **`database.EscapeLike` / `LikeEscapeClause` LIKE 转义单点**：LIKE 模糊参数的通配符转义收敛到 `internal/database` 单点（转义符取 `!`——MySQL 缺省模式下 `'\'` 字面量不可写，三方言公共可写），配 `LikeEscapeClause` 拼接使用；account 关键字检索改接、账号模糊过滤补转义（行为变更见「破坏性变更」），守护测试 `TestEscapeLike` 及 DB 级配对探针同批落地
- **领域审计检索/维度/流式导出面（下游注意）**：`domain_audit_logs` 此前只写不读，现开放管理端查询面三端点——`GET /admin/audit/domain-audits`（分页检索，分页与时间区间口径同操作审计）、`/domain-audits/facets`（对象类型与动作两维度去重词表）、`/domain-audits/export`（CSV/JSON 流式导出，上限 10000 行超限报 12002、游标分批）；导出端点经豁免登记口放行内容协商（浏览器直连下载），登录后受管理端守卫链保护
- **OIDC 统一身份认证登录（account 内置 `oidc` 域，`[modules.account.oidc].enabled` 门控、缺省关）**：管理端新增 15 条路由——公开 3 条（`GET /admin/account/oidc/providers/public` 登录页身份源摘要、`POST /admin/account/oidc/providers/:id/authorize` 发起授权、`POST /admin/account/oidc/callback` 回调换票，仅 IP 级限流、回调登记内容协商豁免）；自助 3 条（`GET/DELETE …/oidc/bindings/me[/:id]`、`POST …/oidc/bindings/authorize`，解绑带防锁死校验，三条登记自助路由表——出厂角色段下仅超管可达、装有授权模块的下游经其角色校验件放行本人路由，同登出/改密形态）；管理 9 条（身份源 CRUD 与 `/:id/test` 测试连接、`/:id/bindings` 绑定分页、`GET /admin/account/users/:id/oidc-bindings`、`DELETE …/oidc/bindings/:id` 强制解绑）。授权码流程带 PKCE S256 + nonce，一次性 state 存主 Redis（GETDEL 原子消费、5 分钟）；绑定回调先鉴权（401 不消耗 state 供刷新重试、归属不符 403 作废）；回调账号解析顺序「既有绑定 → 按账号名自动匹配（可选，仅认 `email_verified`）→ 自动建号（可选）」，自动匹配带超管防接管；身份源 `client_secret` 经 `[app].encryption_key` 密文落库、响应只出布尔；`insecure_skip_verify` 缺省关、仅供内网自签 IdP 调试。关闭态：路由不挂、豁免不登记，两张表 `oidc_providers` / `oidc_account_binds` 仍随 `auto_migrate` 建立；开启需重启（`[modules.*]` 整段不可热）。错误码 11020–11035（中英词条）；登录签发复用 `auth.Service.IssueForUser` 与管理端会话差异件单点 `auth.AdminSession()`；绑定表 `subject` 列宽 191（utf8mb4 组合唯一索引前缀上限的三方言安全宽）；配置、前置条件与安全语义见 `docs/configuration.md`「OIDC 统一身份认证」与 `docs/notes.md`「安全警告」
- **`helper.ParseAdminAccessUser` 与 `middleware.IPOnlyRateLimit`**：guard 链外独立解析管理端 Bearer（面绑定校验、stateful 下 store 一次一验不续期）；仅 IP 级限流件供无账号语义的公开端点挂载（与登录两级限流共用 `enabled` / `ip_per_minute`、键空间独立）（守护测试：`TestParseAdminAccessUser`、`TestIPOnlyRateLimit`）
- **`attr.UserFromPlatformOIDC`**：用户来源枚举新增 `oidc`（自动建号的 `user_stats.from_platform_id` 归因）
- **`internal/archtest` 新增 R9：能力包 service 层禁直接依赖 gorm**：`modules/*/internal/service/` 非测试源码含 `gorm.io/gorm` import 即红——分层契约（DB 操作全部落 DAO、复杂事务下沉 DAO 方法）此前仅是规则句、现落守护；测试文件豁免（夹具可建库）（守护测试：`TestServiceNoGorm`）

### 修复

- 模板存量 86 条清零（含测试）：go-redis 废弃 `ScanIterator.Next`/`Val` 改原生 `iter.Vals` 迭代、`time.Now().Sub` 改 `time.Since`、未检查的 `Close` 与 miniredis 写入显式处理返回值、gorm `Config.Dialector` 嵌入字段改提升字段写法、`reflect.Ptr` 改 `reflect.Pointer`、冗余 nil 判断与错误串大写起句等
- **资源协调器裸跑路径补登记窗内信号转发**：子进程启动期间到达的终止信号此前被消费而不转发，Ctrl+C 要按第二次才停得住（该窗口随 v0.5.8 的协调器发过）；现启动后按已到的信号立即补杀，与多路执行路径同口径
- **refresh 并发轮换互斥提前到凭证校验之前（下游注意）**：per-user 轮换互斥此前在 `Check` 之后加锁——被调度延迟的败者会在胜者删除旧凭证之后才 `Check`，误入「重放 → 族吊销」把胜者新凭证清掉（多端登录被连带登出）；现锁提前到 `Check` 之前，拿不到锁即 fail-secure 拒绝不族吊销。行为取舍：轮换完成后才抵达的迟到旧凭证按重放处置（族吊销），与重放语义既定口径一致

### 性能

- **测试二进制稳定路径缓存**：`go test` 经资源协调器把测试二进制落稳定路径 `.dist/testbin/`（各路子目录 `r<N>/`，同名测试包分属不同路、产物不互踩），包按产物命名拆多路并行链接、槽位池调度（同缓存目录单路互斥，两路同时跑时后到者回落裸跑）——未改动包免重链接，单测档重跑约 60 s → 约 24 s（实测自一台整体偏慢的高负载机器；随缓存温度与机器状态波动）；全量档重跑约 87 s → 约 70 s；任一注入条件不成立自动回落裸跑、行为不劣于此前。配套三环境变量：`TESTRUN_TESTBIN_DIR` 换缓存目录（缺省 `.dist/testbin`，`.dist` 未被 git 忽略则不缓存）、`TESTRUN_TESTBIN_DAYS` 调超龄清理（缺省 30 天）、`TESTRUN_STRIP=0` 关 strip
- **测试二进制 strip 注入**：`go test` 统一注入 `-ldflags "-s -w"`——产物不带符号表与 DWARF，链接更快、缓存目录随之瘦身；`TESTRUN_STRIP=0` 可关（注入 `-o` 的路仍保留 `-w`），需要带符号调试时直跑 `go test`
- **架构守护 import 图一次加载**：`internal/archtest` 的依赖守护此前每个守护测试各自 `go list` 全仓建图；现进程内一次加载、各守护复用（加载失败逐调用落红、不吞错），该包测试 7.0 s → 1.3 s

### 变更

- **sqlite 方言换纯 Go，CGO 全链退场**：sqlite 驱动自 gorm sqlite（mattn/go-sqlite3，需 CGO）换为纯 Go 实现（modernc.org/sqlite 内核，引擎同为 SQLite 3.54.1，经 framework 新增的 `dbutil/sqlite` 子包接入）——构建、测试、镜像整条链不再依赖 CGO：`make build:linux` 产物 sqlite 可直接运行、Dockerfile builder 不再装 gcc、CI 全 job 显式 `CGO_ENABLED=0`。**约束错误消息文本形态变化（调用方注意）**：由 mattn 的 `UNIQUE constraint failed: t.c` 变为 `constraint failed: UNIQUE constraint failed: t.c (2067)`（多出前缀与尾部扩展码）——按完整文本断言错误的调用方改走 `framework/dberror` 的 `IsDuplicateEntry` 等判定（识别已改断言 modernc 错误类型，不受本次变化影响）。**升级注意**：`github.com/glebarez/sqlite` 的驱动注册名同为 `sqlite`，与本模板新方言同进程并存会在 init 时 panic（`sql: Register called twice for driver sqlite`）——下游依赖图含它时，升级须先行移除或改走 `dbutil/sqlite`
- **用户管理请求契约补 `omitempty`（下游注意）**：用户分页 / 新建 / 修改请求中可不传的字段（关键字、账号、昵称、头像、邮箱、密码）加 `omitempty`——`make gen:types` 生成的 TS 类型把对应字段标为可选；前端按「省略 = 保留原值」语义传参即可，无字段形态变化。操作审计检索请求六字段同批补 `omitempty`（`page` 缺省行为见「破坏性变更」），生成类型 `audit-domain-audits.ts` 同口径
- **领域审计导出 CSV 公式注入防护**：导出 CSV 的自由文本列（操作账号、来源 IP、请求 ID、对象类型/ID、动作、变更前后）以公式起始字符（`=`/`+`/`-`/`@`/Tab/CR）开头时自动加 `'` 前缀（OWASP CSV Injection 惯例缓解）——表格软件打开导出文件时这类列按文本呈现、不以公式执行；防护在服务端生成侧，下游如对导出内容做逐字节比对需知晓
- **无本地密码账号改密拒绝（下游注意）**：改密端点（管理端 `PUT /admin/account/auth/passwords`，与用户端同端点同实现）对未设本地密码的账号改报 11031「当前账号未设置本地密码，不支持修改密码」（此前报 11014 原密码错误，语义误导）——无密码账号仅来自 OIDC 自动建号，既有账号不受影响（守护测试：`TestChangePwdRejectsPasswordlessAccount`）
- **管理端删号级联软删 OIDC 绑定**：`DELETE /admin/account/users/:id` 同事务软删该用户的 `oidc_account_binds` 行；OIDC 绑定/身份源的唯一索引用全量唯一 + DAO 同事务「先硬删软删撞键行再插」实现「软删后可重建、解绑后可重绑」，三方言一致——不用 `where:` 部分索引 tag（gorm MySQL 驱动不支持其 WHERE，静默退化全量索引会永久阻断重绑）（守护测试：`TestOIDCProviderNameUniqueRecreatable`、`TestOIDCBindUniqueIndexes`）
- **管理面会话差异件收敛为单点**：`service/auth.AdminSession()` / `AdminLoginAllowed()` 成为密码登录链与免密链的唯一装配源（`service/admin/auth` 改调，行为不变；守护测试：`TestAdminSessionSingleton`）
- **`dao.User` 新增 `UpdateEmailIfBlank` / `SoftDeleteCascadeOIDC`**：OIDC 登录邮箱空才回填（`WHERE id=? AND email=''` 条件单列更新）与删号同事务级联软删绑定（守护测试：`TestUpdateEmailIfBlank`、`TestSoftDeleteCascadeOIDC`）

### 配套

- framework v0.5.5：纯 Go sqlite 方言子包 dbutil/sqlite；dberror SQLite 识别去 cgo 拆分
- Dockerfile 构建缓存与镜像站参数：`COPY go.mod go.sum` 先锁文件（依赖层不随源码变化重建）、构建 RUN 挂模块与编译 cache mount（改源码重建只编译变化部分）、`ARG APK_MIRROR` 可覆盖 apk 镜像站（带空串守卫，缺省 USTC）
- `docs/deployment.md` 补 `updated_at` 契约声明（gorm 三条跳过 `updated_at` 的写法在 MySQL/PostgreSQL 同样被库层刷新、显式写回旧值也不保留，语义化时间戳另立列）与 PG 触发器守护用例、生产清单补镜像钉明确版本一条
- 新增依赖 `github.com/coreos/go-oidc/v3 v3.22.0`（OIDC Discovery / id_token 验签）、`golang.org/x/oauth2 v0.38.0`（PKCE / 授权码交换）、`github.com/go-jose/go-jose/v4 v4.1.9`（测试假 IdP 签发）；下游 go.mod 合并时注意版本取最新

## v0.5.8（2026-12-20）

测试基建版：`make test` / `make test-dev` / `make test-short` 三个测试入口统一经资源协调器启动（多路并发时槽位均分机器资源、编译残留与缓存盘卫生），进程生命周期端到端用例的子进程构建产物进程级复用（cmd/server 包全量测试 64s → 约 5s），数据库方言专属用例门控统一走配置判定；另修管理端用户角色契约的 base64 序列化坑与消息两端 Redis 测试库跨包串扰，并固化 Windows 交叉编译门禁；配套 framework v0.5.4。无破坏性变更（用户角色请求形态纠偏的调用方适配见修复节）。

### 新增

- **测试运行资源协调器（`testhelper/testrun`）**：`make test`（提交前与 CI test job 共用口径，`-count=1` 禁用结果缓存）、`make test-dev`（开发态：迭代用，未改包命中结果缓存秒回）、`make test-short`（轻档：`-short` 跳过重档）三个入口统一经它启动。启动前两件卫生：清理被中断编译留下的 `go-build*` 临时目录（目录自身与内部最新文件 mtime 均超龄 2 小时才判残留，`TESTRUN_RESIDUE_HOURS` 可调、0 关闭）；GOCACHE 所在盘可用比低于 5% 时回收缓存内超龄文件（`TESTRUN_MIN_FREE` 可调）。再按当前活跃并发路数均分机器资源（按 CPU 核数与内存计算）给 `go test` 注入合适的 `-p`——后启动的一份按当时活跃路数（含自己）均分，先启动的保持原值跑完（`-p` 是启动参数，不中途调整），多路并行互不挤爆机器；跑完自动注销槽位，被信号杀掉留下的槽位下次启动按超龄自愈。`TESTRUN_P` 显式覆盖 `-p`；CI 托管环境或 `TESTRUN_OFF=1` 自动只透传不协调。协调摘要落 stderr 一行（`testrun: slots=2 -p=4 mem=16G gocache_free=… residue=1`）；`go run ./testhelper/testrun --check`（加 `-v` 看明细）随时体检、不执行命令
- **数据库方言专属用例门控统一走配置判定**：`config.EnabledDrivers()` / `config.HasDriver()` 按配置声明的持久化连接驱动集合判定（声明即开启，不做连通性探测）；testhelper 配套 `DialectEnabled` / `SkipUnlessDialect` / `TestDSN`（postgres 额外认 `PG_TEST_DSN`——显式给出连接串即视为开启）。`internal/database` 的方言专属用例统一改走该判定：使用者选定方言后其他方言专属用例直接 skip——不按连通可达性判定（可达不等于声明要用）、不再用 sqlite 顶替他方言断言；测试规则同步（`.claude/rules/testing-standard.md` 两档判据）
- **Windows 交叉编译门禁（CI `gate:windows`）**：`GOOS=windows CGO_ENABLED=0 go vet ./...` 全仓固化为独立 job（与 gate 并行），一次覆盖 Windows 无 POSIX 信号面与非 cgo 构建两个维度；测试侧 `SIGHUP` 用例按平台拆分（信号类只在非 Windows 构建，生命周期契约全平台运行），全仓该门零红点

### 修复

- **管理端建号/改用户的 `genres`（角色集）契约 `[]uint8` → `[]int8`**：`[]uint8` 即 `[]byte`，encoding/json 按 base64 字符串序列化——请求契约与实体、model、DAO 层的 `[]int8` 数值数组形状相悖（此前仅靠 `tstype:"number[]"` 覆写 TS 类型，类型面与运行时分裂）。`genres` 的正确请求形态是数值数组，此前按 base64 字符串传参的调用方须改回数值数组；负 `int8` 值经 `uint8` 环绕落到 128–255 段的枚举外角色，现也在请求层拒绝
- **消息两端 Redis 测试库随进程派生**：testhelper 的进程级隔离此前覆盖 cache/主连接/locker，consumer/producer 的 Redis 段仍落配置 db——多包并行跑全量时跨包共用同 topic 互串消息；现与其余 Redis 段同口径派生独占 db（同进程内两端仍同库对通，引擎非 redis 不读该段、不受影响）
- **子进程构建锁的死进程残留自愈并发互拆**：多路并发测试时，持锁进程死亡留下的残留锁自愈不设并发互斥——并发双方都判可自愈、先后清理重建互拆对方的锁，出现两进程同时持锁并发构建，拷贝可能读到被截断重写中的稳定产物；现改为目录改名原子认领（认领目录带本进程 pid），并发自愈只有一个成功者、其余退回等待新锁；认领清理连续失败达 3 次降级独立构建，不再无退避地空转到锁超时
- **方言专属用例对「门控已开、连接串为空」的病态配置显式跳过**：此前该形态以连接失败判 FAIL——误配置被升格为测试失败；现统一显式跳过并在跳过消息写明根因（误配置无害缺测），真实连接失败仍照常报错
- **子进程探活判定平台分载**：探活此前直接调用 POSIX 专属系统调用，Windows 交叉编译下 testhelper 包整体不过；现抽平台文件——POSIX 侧信号 0 探活（无权限视同存活）、Windows 侧恒判不存活（无对应信号语义，仅保可编译）
- **测试配置路径解析与资源协调器体检同源**：`testhelper.GetTestConfigPath` 与 setup 的配置自动发现统一走同一 example 回退；资源协调器的临时目录体检与残留清理同根（`GOTMPDIR` 另设时报告与动作不再各看一盘）

### 性能

- **进程生命周期端到端用例的子进程构建产物进程级复用**：testhelper 起子进程的用例（构建主服务二进制 → 独立配置起进程 → 探活）此前每个用例各链一次完整二进制；现产物落稳定路径并按内容哈希寻址——同进程内首次构建后其余用例只付拷贝（源码变更或并发进程同内容重建时让位，保证产物新鲜）。cmd/server 包全量测试 64s → 约 5s（包测试时间；含测试二进制编译合计约 9s，随缓存温度波动）

### 文档

- **PostgreSQL 语句缓存与 DDL 的交互**：`docs/deployment.md` 增补——多实例滚动升级窗口中，先升级实例跑完 DDL 迁移后，尚未重启实例池内已缓存的语句重执行即报 `SQLSTATE 0A000`，重启自愈；给出分组升级或窗口内重试的处置建议与各方言行为差异。迁移入口（`internal/global/database.go` 的 `MigrateData`）注记同款窗口
- **收尾验证口径统一**：mooth 技能与 `docs/mq.md` 的引擎接线后验证建议统一到 make 测试档（收尾出红核对走闸门态 `make test`、验证类建议走轻档 `make test-short`）；测试规则「运行测试」节回补单用例调试配方（`go test -run 'TestXxx' -v` 直跑、受影响包直跑）并显式化收尾验证口径；`docs/deployment.md` CI 表测试行去冗余括注

### 配套

- framework v0.5.4：SQLite 外键与非空约束识别——`dberror.IsForeignKeyViolation` / `IsNotNullViolation` 此前对 SQLite 约束错误恒 false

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
