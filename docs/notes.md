# 注意事项

> 通用组件访问方式与禁用行为见 `docs/architecture.md`「全局组件访问」；健康检查端点见 `docs/deployment.md`。本文仅列项目特有的陷阱与警告。

## 安全警告

- **JWT 密钥**：`app.secret` 经 `.env` 或环境变量 `SECRET` 注入强随机字符串；存量配置仍带着出厂默认值 `go-quick-server-template` 时，生产形态启动即报错
- **角色名称**：超级管理员角色为 `RoleSuper`（非 RoleAdmin）（守护测试：`TestAdminGuardFlow`）
- **OpenAPI 三方应用缓存**：`open_apps` 表直改（禁用/换钥）后跑 `./main -mode=cmd -cmd.name=openapp:reload` 清缓存即刻生效（TTL 1h 内的旧数据窗口）；**OpenAPI 签名**：`appSecret` 存于 `open_apps` 表不可泄露；`sign-debugger` AppID 仅用于调试，生产环境确保不存在此记录；签名算法不加密传输内容，生产必须走 HTTPS（守护测试：`TestGuardChainShape`、`TestOpenAPPFirstByAppID`）；`Nonce` 必填+验签后查重已封 5 分钟时间窗内原样重放（守护测试：`TestAuthNonceReplayRejected`）——Redis 故障窗内保护归零（fail-open）
- **入参不做 HTML 净化**：用户端与管理端的 GET 查询参数与 JSON/表单/多部分表单字符串值逐字到达控制器、入库前不被改写（守护测试：`TestXSSFilterLeavesInputUntouched`）；XSS 的防线在输出侧——安全响应头、上传类型白名单、URL scheme 校验、前端文本插值。确需净化的富文本字段在 `internal/httpserver/xss_filter.go` 按路由与字段显式开启：追加 `middleware.WithXSSRouteFieldPolicy("/user/articles", xss.PolicyUGC, "content")` 即该路由（含子路径）的 `content` 按 UGC 策略净化、其余字段与其余路由仍逐字放行；该选项须排在 `WithXSSGlobalPolicy` 之后（顺序反了会把那条路由的所有字段都净化），不要用 `WithXSSGlobalFieldPolicy`（全局策略为不净化时过滤器整件跳过，它不生效）
- **登出与改密不使已签发的 access 立即失效**：无状态会话（默认）下登出只吊销刷新凭证（阻断续命），改密同此；已签发的 access 在到期前仍可通过各实例的验签——残留窗口上限即 `[app].access_token_ttl`（整数秒，默认 1800 即 30 分钟；改后需重启）加验签宽限（30 秒）。需要「即时失效」的部署改用有状态会话（`[app].session_mode = "stateful"`，登出后所有实例立即可见）或调短该时长（守护测试：`TestLogoutRevokesRefreshButKeepsIssuedAccess`）
- **HTTP 缓存规则是白名单**：`[server.<port>].cache.rules` 不列 = 不缓存；缺省规则只缓存鉴权之后的受保护路由（命中不跳过鉴权），改规则需重启（守护测试：`TestGuardCacheTailAfterAuth`、`TestGuardChainCacheTailGated`）；公开路由须显式 `scope = "public"`，指向受保护路由的 public 规则不生效并告警（守护测试：`TestHTTPCacheForPublicSkipsProtectedRoutes`）；开放面的维度是已验签的应用，冒用 App-Id 头读不到别家应用的缓存（守护测试：`TestGuardCacheTailRequiresValidSignature`）
- **远程配置未启用签名校验**：`-conf=https://…` 而 `-conf-pubkey` 未给时启动 WARN `remote config signature verification disabled (no -conf-pubkey)`（守护测试：`TestGetConfigFilenameHTTPPolicy`）——主配置对进程是最高信任输入（数据库 DSN、密钥引用、管理端密码都在其中），此形态下链路完整性不设防：配置中心被攻破或内容在传输中被篡改，进程下个轮询周期即照单全收。生产建议配公钥验签（签发与挂载见 `docs/deployment.md`「远程配置：签名与轮询」）；验签开启后配置与 `.sig` 必须成对发布，只更配置不同步签名则保留旧配置（启动期直接拒绝）
- **`-conf-allow-http` 放行明文远程配置**：远程配置缺省仅 https，该旗标显式放行 `http://` 并告警 `remote config over plain http`（守护测试：`TestNewRemoteHTTPPolicy`）——明文链路上配置与签名可被整体替换（攻击者连 `.sig` 一起换，验签防不住），且内容对链路观察者可见；仅限链路自认安全（同可用区内网、已另行加密）的场景，跨公网拉配置一律 https + 公钥验签
- **远程配置签名校验不防回滚**：`-conf-pubkey` 验签防的是「配置中心被攻破或误发布导致的任意内容注入」——私钥不在配置中心，攻破者签不出新内容；但它**不防回放**：攻破者可把配置与 `.sig` 一并回退到任一历史已签名版本——恢复已收紧的 CORS 白名单/数据源连接串、复活已下线的端点。签名只对字节负责，无版本号/时间戳校验，进程侧的拉取验证器（ETag/Last-Modified）是内存态、重启清零——旧版本重新发布即作为「新变更」通过验签落盘生效。缓解：配置中心侧保留发布审计与告警（发现内容回退即人工介入）；密钥轮换与版本标识纳入签名覆盖范围留后续设计
- **OIDC（启用 `[modules.account.oidc]` 时）**：`insecure_skip_verify` 仅供自签证书 IdP 的内网调试、生产禁用（仅影响后端出站 TLS，缺省 false）（守护测试：`TestClientInsecureSkipVerifyAppliesWithoutInternalURL`）；`redirect_uri` 白名单校验、固定优先，换票只认 state 保存值（守护测试：`TestRedirectURIValidation`）；`client_secret` 密文落库不回显（守护测试：`TestProviderCreate`）；一次性 state（GETDEL 原子消费、5 分钟）与绑定回调先鉴权——401 不消耗 state 供刷新后重试、归属不符 403 作废且绝不误报 401（守护测试：`TestCallbackBindPurposeAndCSRF`）；按账号自动绑定仅认 `email_verified` 的 claim 且带超管防接管（守护测试：`TestCallbackLoginAutoBindByAccount`）；公开端点不拼 IdP 错误细节（排障靠 Warn 日志）

## 常见陷阱

- **登记区重复键：mooth 拒绝生成、守护判红，两面各管一半**：`anchor.InsertSorted` 对排序键已存在的条目返回 `ErrDuplicateKey`（点名键与行号）而不复插——幂等标记失配（手改过空格、端口常量）但键相同即报错，核对后重跑；守护 `registration_order_test.go` 对相邻等键判红（严格 `<` 看不见相邻等键，正是它的盲区），消费者区键取 `Topic+处理器`（处理器取 `Handle` 或原生 `Handler` 字段，注册表二选一）——同 Topic 异处理器扇出合法不红、同 Topic 同处理器才是重复；`Handle` 为闭包时键在首个参数逗号处截断，同 Topic 多个闭包消费者会被判重复——扇出请用具名 handler；面区同一挂载目标两行即使端口常量不同也判红（一面一挂载）（守护测试：`TestRegistrationOrderSynthetic`）
- **`updated_at` 兼任「配置/凭证变化时间」在 PG 下必失效**：PG 迁移装了触发器 `gorm_set_updated_at`（`internal/database/migrate_pg.go`）——行变化且 `updated_at` 未被显式改动时自动顶成当前时间，`UpdateColumns("status")` 想「改状态不抬 updated_at」的技巧在 PG 上不生效；识别特征是 sqlite 档全绿、只在 PG 档红。正形：`updated_at` 只表达「最后修改时间」，「配置/凭证最近一次变化」「进入当前状态的时刻」另建专用列（`config_changed_at` / `status_changed_at`），迁移回填 `= updated_at`（未守护）
- **OIDC 关闭态两表仍建**：`[modules.account.oidc].enabled=false`（或缺省）时不挂路由、不登记豁免，但 `oidc_providers` / `oidc_account_binds` 两张表仍随 account 基线闭包 `auto_migrate` 建立——与 audit 整模块级 `enabled=false` 不建表不同；域级无按表开关，开启只需重启（守护测试：`TestAdminAPIRoutesOIDCGateOff`）
- **account 段改声明式结构体后自写键不再静默**：`[modules.account]` 登记了私有配置结构体（`oidc` 子段），段内未声明的键（拼错、退役键、下游自加键）解析时告警点名、且不再收进 `config.Current().Modules["account"].Extras`——曾把自写键放该段经 `Extras` 读取的须迁到自有模块段；`db_connect` 平台键行为不变（守护测试：`TestOIDCEnabledReadsDeclaredConfig`）
- **Cache 禁用但代码使用**：DAO/Service 调用 `global.StringCacheManager()` 前未检查错误，导致运行时 panic（守护测试：`TestAccessorsDisabledReturnError`）
- **stateful 会话需 Redis**：`session_mode=stateful` 而 Redis 未启用时，登录/刷新链返回明确错误（11011，指引启用 `[data.redis]` 后重启）；验签守卫在挂载期 fail-fast（panic），无内存降级（守护测试：`TestStatefulStoresRedisDisabled`、`TestStatefulGuardsFailFastWhenRedisDisabled`）
- **模式别名**：`cron`/`job`/`cronjob` 等效；`cmd`/`command` 等效（未守护）
- **热重载**：watch 加载链给出的监听集合（主配置、覆盖层与 `.env`，含启动时缺席、运行期才创建的），重载为原子整体替换（并发安全）（守护测试：`TestSwapAtomicity`、`TestConcurrentSwapAndRead`、`TestFileServerWatchAfterRemoveRecreate`、`TestFileServerWatchAfterRenameReplace`）；不可热段变更**拒绝整次重载**、保留旧配置——同次落盘的可热段变更也不单独生效；DB/Redis 连接与 `[app.trace]`/`[app.metrics]`（provider 装配期固化）等属此列，改动需重启（守护测试：`TestReloadConfigRejectsUnhotChange`、`TestReloadConfig_MixedChangeRejectsWholeReload`）。限流/审计的 `enabled` 开关与 CORS 白名单热更生效（未守护）（审计建表随启动态，**启用审计需重启**（守护测试：`TestMigrateEnabledGate`））；限流**限额**挂载期定值，改动需重启（未守护）
- **OTLP 不可达**：`otlp_endpoint` 配了但 collector 连不上——不 crash、不阻塞启动（批量导出异步重试）（守护测试：`TestInitUnreachableEndpointStillSucceeds`）；错误经 otel ErrorHandler 收敛进 slog（`otel error` 行），排障先查 collector 可达性与 endpoint（`host:port`，`http://`/`https://` 前缀自动剥离）
- **MQ 链路传播口径**：kafka 经消息 header 双向传播（不改消息体）（未守护）；redis/httpsqs 仅对 **JSON 消息**生效——traceparent 等字段内嵌进 JSON payload，注入会向 payload **追加字段**（异构消费方需知晓解析时忽略未知字段）；业务代码向引擎 API 传 ctx 即自动传播（生产注入/消费提取），无需手工传字段（守护测试：`TestTraceMQRedisProducerMessageCarriesTraceparent`、`TestTraceMQRedisProduceSmoke`）
- **prod 必须配 `cors.origins`**：`[server.user/admin].cors` prod 未配置 = 跨域全拒（fail-secure）——前端跨域调不通先查这条（守护测试：`TestCORSModes`、`TestCORSNonProdAllowsAll`、`TestCORSPassesNoOriginRequests`、`TestOriginMatcher`）（启动时 warn 一条；仅显式的本地/测试环境全放行，未识别取值按生产形态处理，白名单支持热更（未守护），语义见 `docs/configuration.md`「CORS 跨域白名单」）
- **`[app.metrics]` 不热更**：改动需重启（MeterProvider 装配期固化）（未守护）；`prom_addr` 留空 = 不开启 Prometheus 出口（守护测试：`TestMetricsPromBuildsProvider`、`TestMetricsOTLPOnlyBuildsWithoutProm`、`TestMetricsDisabledKeepsNoop`），按示例段开启后 `/metrics` 默认仅本机 `127.0.0.1:6061`——暴露给监控系统需改可达地址
- **sqlite 驱动为纯 Go 实现**（modernc.org/sqlite，引擎与 mattn 同版）：`make build:linux`/CI 产物默认配置可直接运行；约束错误消息文本形态为 `constraint failed: UNIQUE constraint failed: t.c (2067)`，按完整文本断言的调用方注意（形态守护在 framework dberror 的 `TestSQLiteDuplicateEntry`）
- **唯一约束冲突判定走 `framework/dberror.IsDuplicateEntry`（按驱动错误类型）**：`errors.As` 穿透 `xerror.WrapWithXCode` 包装链直达 `*mysql.MySQLError` / `*pgconn.PgError` / `*sqlite.Error`，DAO 包装后照常识别、三方言一致；按错误消息文本匹配会随驱动文本形态变化失配（上条 sqlite 文本形态即一例），且消息含 `23505` / `unique constraint` 的任意错误都会误判——模块内零实体的通用判定一律直连家族包现成件（守护测试：`TestWrapUpdateErr`）
- **sqlite 时间过滤参数须过方言适配**：比较条件里的时间参数走 `database.TimeArg(db, t)`——sqlite 驱动把 time.Time 按值自身偏移落成 TEXT（Go String() 形态 `"2006-01-02 15:04:05.999999999 -0700 MST"`），参数偏移与行偏移不一致（调用方给 UTC 时刻即如此）即退化为跨偏移的字符串比较、日界附近的行漏检；sqlite 形态下参数被格式化成与落盘一致的本地偏移文本，MySQL/PG 仍传 time.Time（驱动按时间类型比较）；前提是库内时间均为同一进程时区写入（部署常态）、时区无 DST（或比较不落回拨重叠时段）；领域审计行（`domain_audit_logs.created_at`）的偏移随发送方进程时区（事件 JSON RFC3339 带偏移、消费侧按值落盘），一体运行/同时区部署常态下无感，分进程异时区部署成真实形态时再评估消费侧 `time.Local` 归一（该表是上句前提的例外来源）（守护测试：`TestSQLiteTimeColumnTextLayout`）。升级到 v0.5.9+ 后，若曾自写 sqlite 时间参数格式化（如 DAO 包内私有时间布局常量），统一改走 `database.TimeArg`；排查时注意被其他失败盖住的漏迁点（先例：下游 release DAO 两处被视图错误盖住、修视图后才暴露）。
- **LIKE 模糊参数须经 `database.EscapeLike` + `database.LikeEscapeClause` 配对转义**：不转义即全表通配（用户输入的 `%`/`_` 变成通配符，`account=%` 即全表）；转义符取 `!`——反斜杠作转义符没有三方言公共的 SQL 字面量写法：MySQL 缺省模式下字符串字面量内反斜杠是转义符、`ESCAPE '\'` 吃掉收尾引号，写 `'\\'` 则 PG（standard_conforming_strings=on 缺省）与 sqlite 视作两字符字符串、ESCAPE 要求单字符（守护测试：`TestEscapeLike`、`TestEscapeLikePairedWithClause`）
- **rate_limit 的 `enabled` 缺省=开、audit 的 `enabled` 缺省=关**：rate_limit `*bool` nil=开（安全默认，显式 `false` 才关）（守护测试：`TestLoginRateLimitMounted`、`TestLoginRateLimitDefaultLimits`、`TestLoginRateLimitDisabled`）；audit 普通 bool 默认关（用户裁定 2026-11-28，显式 `true` 才开），且 **false/缺省启动不建表**（迁移门控随启动态——启用审计需重启）（守护测试：`TestAuditEnabledGate`、`TestMigrateEnabledGate`、`TestAuditMiddlewareDisabled`）；运行期热开而表未建=写失败丢批（不阻塞请求）（未守护）
- **审计容忍丢条**：异步批量落库，缓冲满即丢弃（原子计数、每 256 次告警一条，首条即告警）；落库失败即丢批（逐批 error 日志、无计数），均不反压业务——审计不是强一致账本，强合规项目自行加密落库（守护测试：`TestWriterDropWhenFull`、`TestWriterTickerFlush`、`TestAuditFlushOnRelease`、`TestAuditFlushRespectsCtx`）
- **存量 `failed_jobs` 记录不可按名重放**：修复前落库的 `JobName` 为常量 `crontab.funcJob`（所有 job 包同一适配器），按名无法定位原任务；修复后落库为 registry 真名（只保增量）（守护测试：`TestFailedSaverForBindsJobName`、`TestReplayJobTriggersByName`）
- **定时任务默认 1 小时超时**：`[job] timeout`（整数秒，未配置取 3600，`0` 关闭），任务登记项声明 `Timeout` 时以任务为准；超时经轮次 ctx 取消传达——任务体必须使用传入的 ctx，内部另建 `context.Background()` 的任务不受约束。超时轮记入 `failed_jobs`（原因列以「超时：」开头），可按名重放（守护测试：`TestJobTimeoutSavedToFailedJobs`、`TestJobTimeoutPrecedence`、`TestWrapAppliesTimeoutToRoundCtx`）
- **定时任务 panic 转失败入表**：任务体 panic 由运行器转为该轮失败，落 `failed_jobs`（可按名重放；原因列以「panic: 」开头、后接调用栈），日志带堆栈；指标按 `result=error` 计数（守护测试：`TestJobPanicSavedToFailedJobs`）
- **cron 锁 TTL 语义**：gomooth/locker v0.2.0 redislock TTL=30s + 看门狗 10s 续期——持有者存活不过期（超长任务安全）、崩溃 ≤30s 释放，无需人工清理崩溃残留锁（未守护）
- **分块上传**：管理端分块上传的块编号从 0 起——`uploader-chunk-number` 首块为 0、末块为 `uploader-chunks-total - 1`（与 huge-uploader 的约定一致，无需前端额外配置）（守护测试：`TestChunkRequestValidateAcceptsZeroBasedRange`、`TestFinalizeChunkMergesZeroBasedChunks`）；分块数上限 100（守护测试：`TestChunkRequestValidateAcceptsUpperBounds`、`TestChunkRequestValidateRejectsOutOfRange`）；单块大小受请求体上限约束（`[server].max_body_bytes`，缺省 10MiB）——前端库 huge-uploader 缺省分块 10,000,000 字节，在缺省上限内（未守护）；合并后的文件上限 200MiB（守护测试：`TestFinalizeChunkRejectsOversizedResult`）；合并由末块触发，缺块时报「分块未上传完整」，补齐后重发末块即触发合并（守护测试：`TestFinalizeChunkRetriesAfterMissingChunks`）；客户端对同一文件应串行上传——服务端不对同一 FileId 的并发合并加互斥（未守护）
- **HTTP 缓存开启后须配规则**：`[server.<port>].cache` 只写 `enabled = true` 不会缓存任何响应——规则是白名单；`path` 是路由模板而非 URL 前缀，多条命中取后配置者；整段改后需重启（守护测试：`TestHTTPCacheForGuardMountGate`、`TestHTTPCacheForGuardCachesListedRoutesOnly`）
- **构建与测试统一 `-trimpath`**：经 Makefile 导出 `GOFLAGS`（追加不覆盖）与协调器注入，`make` 发起的 go 命令与经 `testhelper/testrun` 的 `go test` 一律带 `-trimpath`——编译缓存键不含绝对路径，多 worktree / 多份检出共享同一套 GOCACHE 条目与测试二进制缓存。代价：panic 栈、测试失败输出与 `runtime.Caller` 的文件路径为模块相对路径（如 `server-api/internal/config/load_test.go`）。测试里定位仓根一律 cwd 相对（`go test` 的 cwd 是包目录）或 `testhelper.FindProjectRoot()`，勿用 `runtime.Caller` 的文件路径；直跑 `dlv` 调 `make build` 产物需 `substitute-path`。不走 make 的直跑（`go test -run … ./<pkg>/`、GoLand 运行器、裸 `go build`）不带 trimpath，GOCACHE 会多一套条目——有意接受（守护测试：`TestMakefileExportsTrimpath`、`TestRuntimeCallerFilepathAllowlist`）

## SSE 事件流端点

服务端推送事件流（SSE）的写头、帧写出与续传游标走 `github.com/gomooth/pkg/http/sse`（`SetHeaders` / `Cursor` / `WriteEvent` / `WriteEventID` / `WriteComment`，`io.Writer` 口径——service 层可直接写）；范本端点 `GET /admin/example/stream/demo`（`modules/example/adminapi/stream`）。约定五条：

- **内容协商豁免先登记**：事件流的 Accept 非 JSON 媒体类型，守卫链的 RESTFul 段会判 400——面壳挂载相位 `registry.RegisterRESTFulIgnore(port, method, prefix+"/…")`，与路由同一前缀表达式；真实 guard 链下无 token 得 401 而非 400 即豁免生效（守护测试：`TestStreamDemoRESTFulIgnoreRegistered`、`TestStreamDemoGuarded`）
- **鉴权、归属与参数校验先于写头与首帧**：头一旦发出就不能再改状态码（未守护）
- **读取中断写 `event: error` 帧**（`data: {"message": …}`）且不写 end 帧——截断伪装成正常结束会让前端把残缺数据当完整（未守护）
- **客户端断开 / 写失败是流的正常终点**：安静收口返回，不上抛（守护测试：`TestStreamCancelStopsWithoutEnd`）
- **终态收口帧 `event: end` / `data: {}`、心跳用注释行**；`data` 多行由助手按规范拆成多条 `data:` 行，空 `data` 与含换行的 `event` / `id` / 注释文本报错（守护测试：`TestStreamDemoFrames`）

反向代理须关闭事件流 location 的缓冲（`docs/deployment.md`「端口隔离与 URL 约定」）。事件流路由也不得被 `[server.<port>].cache` 的规则命中——HTTP 缓存件会把整个响应体缓冲成缓存条目，流式推送失效（缓存缺省关闭且规则为白名单，不给事件流路由写规则即无此问题）（未守护）。

## 性能提醒

- 数据库连接池 `max_idle=10`、`max_open=100` 为默认值，高负载场景需要调整（未守护）
- 避免 N+1 查询，使用 GORM Preload
- 热点数据用模块 `internal/cache` 层缓存，设置合理过期时间（默认 15 分钟，防止缓存永存）（未守护）
- Job 防重入默认由 crontab 运行器承担：跨实例靠分布式锁（键 `jobTask:{任务名}`，需启用 locker），同进程靠运行器内的任务名级互斥——分布式锁对同一实例可重入，拦不住同进程重叠，上一轮未结束即本轮跳过（守护测试：`TestLockedJobRunsAndReleases`、`TestLockedJobRunsWhenLockerUnavailable`、`TestLockedJobSkipsOverlappingRound`、`TestLockedJobPanicStillReleases`）；仅特殊键语义（跨任务互斥、与命令共键）才在任务体内用 `global.Locker()` 自理（键 `jobTask:{业务域}:{动作}`）。任务体不响应取消时，超时返还后进程互斥随本轮释放、下一轮可开始（未守护）
- OpenAPI 限流随端口装配（`internal/server/openapiport` 的 `ipRateLimit()`，IP 50 次/秒；Redis 未启用自动降级直通，运行期故障 fail-open 放行）保护后端（守护测试：`TestFaceMiddlewarePassthroughWhenRedisDisabled`、`TestIPRateLimitStoreErrFailOpen`）
- **idgen 多实例部署须各配不同 `[app].idgen_worker_id`**：同 ID 双实例序列独立必撞 ID（越界启动报错有守护，同值多实例无运行期检测——部署纪律，未守护）

## 扩展点

- **新增数据库连接**：在 `data.persistent.connects` 加配置 → 在 `modules/<模块>/internal/` 下建 model/dao/cache/filter/attr 子目录→ `global.Database().Get("连接名")` 取连接
- **新增缓存/锁引擎**：配置引擎 → 在平台层实现适配器（锁现于 `internal/global/internal/locker`）

## panic 日志采集与错误感知

服务各运行形态发生 panic 时的留痕与自愈行为（含堆栈、可经 `trace_id` 关联链路，均落 `storage/logs/<形态>/` 文件日志）：

| 场景 | 进程 | 行为 |
|---|---|---|
| HTTP handler panic（三端口） | 存活，返回 500 | `httpserver.Recovery` 落 Error 日志（method/path/ip/panic/stack/trace_id）；断连（EPIPE/ECONNRESET）与哨兵（`http.ErrAbortHandler`）降级 Warn 短行不打堆栈 |
| 定时任务 panic | 存活 | 运行器把 panic 转为该轮失败：日志带堆栈与轮次 trace_id，失败记录落 `failed_jobs`（可按名重放）；指标按 `job.run.total{result=error}` 计数 |
| MQ 消费 handler panic（四引擎） | 存活 | 平台桥接层把 panic 当一次处理失败：按引擎重试策略重试，耗尽后落 `failed_listeners` 并确认消息；重试与安置期间所在队列/分区的其他消息等待（各引擎时长与安置失败时的行为见 `docs/mq.md`「毒消息与失败安置」）（守护测试：`TestRedisEnginePoisonMessageSettled`） |
| MQ 引擎内部 panic（非业务处理器） | 存活 | 引擎自愈：redis/httpsqs 消费循环退避重启，kafka/rabbit 就地消化后重投；该消息不确认留待重投（未守护——驱动仓域行为） |
| 一次性命令 panic | 受控退出 | 转失败上抛（非零退出码）+ 日志带堆栈 |
| 启动期 panic（配置加载后） | 受控退出 | 尽量落一条文件日志后非零退出 |

注意事项：

- **云日志直写不覆盖日志器就位前的 panic**：`[app.log.ship]` 开启时上云的只是 slog 记录——配置加载前（日志器就位前）的启动 panic 仍只落 stderr，stderr 兜底采集照旧（见 `docs/deployment.md`「日志采集兜底」）。
- **访问日志的 `trace_id` 属性与 OTel trace 字段并存**：云日志直写的记录里，访问日志行自带的 `trace_id` 属性与 OTel 的 `trace_id`/`span_id` 字段同值并存——前者本地行关联用、后者云端按链路关联用，非缺陷。
- **HTTP panic 的 trace_id 为显式提取**：panic 展开时 span 已结束，框架 logger 的自动注入（门为 span 是否在录）不再生效，`Recovery` 内直取 SpanContext 拼入日志属性——两种机制并存是结构使然，非冗余。
- **毒消息（poison message）**：同一条消息让处理器反复 panic 或返回错误时，各引擎缺省重试 3 次，耗尽即落 `failed_listeners`、消息确认、队列继续；修复处理器后用 `failed:replay` 重放。**失败表不可用时**（数据库故障）安置就地退避重试（1 秒起、封顶 30 秒）并限频告警，期间该队列/分区停在这条消息后面，落库成功后才确认，处理器不会重复执行；停机时取消重试，消息不确认、保留待重投；httpsqs 消息已读走，此时无法保留（守护测试：`TestRedisEngineSettleFailureRetriesInPlace`）（其余引擎为实跑与驱动源码结论，未守护）。
- **panic 请求的访问日志与指标缺口**：`HttpLogger`/`Metrics` 中间件在 panic 展开时跳过（无 defer），该请求无访问日志行、无 `http.server.requests` 打点——Recovery 日志已含 method/path，感知不缺角；如需补齐另行评估。
- **业务自建 goroutine** 的 panic 不在任何恢复层内，会直接终止进程（stderr + 非零退出）。需要自愈时参照 MQ 引擎的自愈 goroutine 模式（`gomooth/mq/engine` 的 `GoRestart`）。
- 配置加载（`InitLogger`）之前的启动 panic 结构上无法落文件日志，仅 stderr——部署侧兜底建议见 `docs/deployment.md`「日志采集兜底」。

## 出站 HTTP 调用

**统一走 `xclient`（`github.com/gomooth/pkg/http/xclient`，resty 预接线工厂）**：W3C traceparent 链路注入、出站指标（`http.client.requests`：方法/主机/状态码）、错误路径日志内置；超时缺省 10s、重试/BaseURL/固定头可配；三方证书非正式场景有 TLS 选项（`WithTLSInsecureSkipVerify` 跳过校验——中间人风险自担；`WithTLSRootCAs(pool)`+`LoadCertPool(pem...)` 自定义受信 CA，校验保持开启，优先用后者）。入站提取与响应头回写由 HTTP 端口中间件自动完成（见 `docs/configuration.md`「链路追踪」）：

```go
client := xclient.New()                                  // 基础形态
client := xclient.New(xclient.WithTimeout(5 * time.Second),
    xclient.WithRetry(3, 100*time.Millisecond, 2*time.Second,
        func(r *resty.Response, err error) bool { return err != nil || r.StatusCode() >= 500 }),
)                                                        // 超时与重试
resp, err := client.R().SetContext(ctx).Get(url)         // 携链路 ctx 即自动注入
```

标准库直用（无 xclient 的场景）仍走 `internal/telemetry.InjectTraceHeader(ctx, h)`——当前 ctx 无有效 span 时不注入（no-op）（守护测试：`TestInjectTraceHeaderNoSpan`、`TestInjectTraceHeaderWithSpan`）：

```go
req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
if err != nil {
    return err
}
telemetry.InjectTraceHeader(ctx, req.Header)
```

**Redis 运行期故障的降级口径**（登录限流/开放面 nonce 查重/幂等键统一）：放行+告警（fail-open）——Redis 是可选组件、上述均为软保护，不连坐可用性；故障窗内对应保护归零，恢复即自愈。

## 错误码新旧映射（号段归一迁移参考）

通用语义码与框架域码已迁入 5 位 10 段（10000-10999）族平台段；前端按
下表对码即可。**窗口期纪律**：只升依赖不重生成树的项目，模板内的
example 模块码（10001 → 14001）须同步迁移或删除——新平台码 10001 与
老 example 10001 数值同段重叠，不处理会出现同码双义。

| 符号 | 旧码 | 新码 | 归属 |
|---|---|---|---|
| ErrorBadRequest 等 3xxx 十码 | 3001-3010 | 10001-10010 | `shared/ecode` |
| ErrorAuthParams 等 4xxx 五码 | 4000-4004 | 10100-10104 | `shared/ecode` |
| ErrJWTSecretNotSet | 11001 | 10201 | pkg `http/jwt` |
| ErrJWTTokenInvalid | 11002 | 10202 | pkg `http/jwt` |
| ErrJWTTokenExpired | 11003 | 10203 | pkg `http/jwt` |
| ErrJWTTokenRevoked | 11004 | 10204 | pkg `http/jwt` |
| ErrMQPublish | 14001 | 10301 | mq 本体 |
| ErrMQConsume | 14002 | 10302 | mq 本体 |
| ErrCacheMiss | 13001 | 10401 | framework `cache` |
| ErrCacheReadFailed | 13003 | 10402 | framework `cache` |
| ErrCacheNotInitialized | 13004 | 10403 | framework `cache` |
| ErrDBConnect → DBConnectFailed | 12001 | 1007 | xerror 上游 DB 族 |
| ErrStoragePathInvalid | 15001 | 10501 | pkg `storage` |
| ExampleInternalError | 10001 | 14001 | example 模块 |
| SessionRedisDisabled | 4001 | 11011 | account `internal/ecode`（原定义在 helper 包） |

集中定义包（framework/xcode）已随迁移退役；account 会话依赖码 4001 补
迁 11011；其余 8 个无消费码（10000/10005/13002/14003/15002/
16001-16003）直接消亡，无映射。

## 会话与幂等的两处既定取舍

- **refresh token 重放即族吊销（严格形）**：网络重试双发同一 refresh token 时，第二次到达即判重放——吊销该用户整族 refresh 凭证、强制重登。这是有意的安全侧取向（重放=可能的窃取信号，宁误伤不放过）；依赖「客户端重试恒用上一次成功响应的新凭证」的调用方不受影响。
- **开放面幂等键挂载期定形**：`[server.openapi].idempotency` 的 Redis 依赖在端口装配期探测——挂载时 Redis 未启用则该幂等件整窗不挂载（无运行期恢复）；`enabled` 每请求读（热关即直通）。重启后恢复。
