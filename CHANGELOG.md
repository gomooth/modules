# Changelog

本文件记录模板仓对外可见的变更。使用者经 `mooth upgrade-template` 升级时，报告会引用此处条目。发版（tag）必附条目，破坏性变更显式标注。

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
