# example 示例模块

ecode: 14xxx

示例模块是脚手架（mooth new-module）生成物的范本：演示定时任务、一次性命令、
redis 单引擎的消费者声明、internal/core 的任务体、消息词汇表与生产范本，
以及经 `account.UserBriefs` facade 只读消费其他模块。

- 定时任务：`example.simple`（*/10 * * * *，业务入口 internal/core）
- 命令：`example-simple`（-mode=cmd -cmd.name=example-simple -cmd.args=ver:v1）
- 消费者：redis（topic=test，常量 `core.TopicTest`）
- 生产：`core.PublishTest`（example-simple 容错调用示范）

## 与 mooth 生成基线的形态关系

本范本不是单次 `mooth new-module` 的原始输出，而是基线与追加命令的有意组合：
任务与命令取 new-module 出厂形态；消费者（`consumer/test.go`、`core.TopicTest`）
与生产范本（`internal/core/producer.go`）是 `mooth add-consumer`/`add-producer`
在既有模块上追加的形态，演示脚手架先建模块、再按需追加的能力。mooth 脚手架
仓的渲染基准快照（render golden，`testdata/golden/render/example`）才是纯
new-module 基线形态——含数据层与 `facade.go`/`migrate.go` 骨架、无追加产物；
本范本无表，未携带这部分骨架。两者形态差是设计意图而非漂移，对照 new-module
原始输出以渲染基准快照为准。

## 管理端面 `stream` 域（SSE 事件流范本）

面壳来自 `mooth add-face example --face admin`（承接上文「基线 + 追加命令」的形态关系），
`stream` 域为手写范本：`GET /admin/example/stream/demo?count=N`（受保护）演示一条服务端
推送事件流端点怎么长——

- **内容协商豁免**在面壳挂载相位登记（`registry.RegisterRESTFulIgnore`，与路由同一前缀
  表达式）：事件流的 Accept 非 JSON 媒体类型，不登记会被守卫链的 RESTFul 段判 400
- **参数校验先于写头**：`count` 绑定或范围（1–10）不过即 400 JSON，头一旦发出就不能再改
  状态码
- **续传**：`sse.Cursor` 取 `Last-Event-ID` 请求头、回落 query `after`，从游标之后续推
- **帧契约**：注释预热 `: connected`、`event: tick` 帧 `id` 带序号、`event: end` 收口帧；
  客户端断开是流的正常终点（不上抛、不写 end 帧）
- 写头与帧写出走 `github.com/gomooth/pkg/http/sse`（`io.Writer` 口径，service 层直接写）

约定全文见 `docs/notes.md`「SSE 事件流端点」。测试：`go test ./modules/example/...`。
