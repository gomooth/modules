# pkg/http/sse

服务端推送事件流（SSE）响应助手：`SetHeaders` 写事件流响应头、`WriteEvent`/`WriteEventID`/`WriteComment` 写帧与心跳（每帧单次写出并立即冲刷）、`Cursor` 读续传游标（`Last-Event-ID` 头优先，回落 query `after`）。载荷由调用方序列化，帧写出走 `io.Writer`，controller 与 service 层都可调用。

## 何时用 / 何时不用

推送进度、长任务状态等单向事件流用本包；不要另写 `text/event-stream` 头拼帧——换行/NUL 撕裂帧等规范细节本包已处理（`ErrInvalidField`）。双向通道用 WebSocket（不在本包范围）。反向代理缓冲由 `X-Accel-Buffering: no` 头规避（nginx 缺省尊重）。

## 陷阱

- `SetHeaders` 必须在写出首个字节之前调用，且鉴权/参数校验须在此之前完成——头一旦发出就不能再改状态码；不写状态码（首次冲刷时提交 200）。
- 内容协商类中间件可能拒绝事件流媒体类型（Accept 非 JSON），路由需按其豁免机制登记。
- `data` 为空客户端不派发（`ErrEmptyData`）；event/id/注释含换行、id/event 含 NUL 均报 `ErrInvalidField`。
- 写手须实现 `http.Flusher` 才冲刷（Gin 响应写手满足），否则静默跳过。

## 最小示例

```go
sse.SetHeaders(ctx) // 首字节前
lastID := sse.Cursor(ctx)
for ev := range events {
    if err := sse.WriteEventID(w, ev.ID, "progress", ev.Payload); err != nil {
        return // 写错误原样返回
    }
}
_ = sse.WriteComment(w, "") // 心跳：":\n\n"
```

## 签名
`go doc -all github.com/gomooth/pkg/http/sse`
