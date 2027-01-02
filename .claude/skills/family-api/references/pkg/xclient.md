# pkg/http/xclient
> 使用方零引用，用前评估收益。

预接线出站 HTTP 客户端（resty 封装）：链路注入（W3C 透传，无有效 span 零副作用）、出站指标计数、错误路径日志恒生效不可关；可配超时（缺省 10s）、重试、BaseURL、固定头、TLS 受信池。

## 何时用 / 何时不用

服务端向三方/内网服务发出站 HTTP 时用；`New` 返回 `*resty.Client`，后续请求直接用 resty 原生 API（`SetContext` 携带链路 ctx 即自动传播）。跳过证书校验仅限可信内网/调试——自签证书应经 `LoadCertPool` 入 `WithTLSRootCAs` 受信。

## 陷阱

- `WithTLSInsecureSkipVerify` 有中间人风险：仅用于可信内网或调试，生产优先 `WithTLSRootCAs`。
- `WithRetry` 缺省不重试；谓词 nil 时 err 非空即重试，重试区间 [wait, maxWait]。
- 链路注入与指标不可关闭——不需要观测的极端场景须自行换裸 resty。

## 最小示例

```go
client := xclient.New(
    xclient.WithBaseURL(base),
    xclient.WithTimeout(5*time.Second),
    xclient.WithRetry(3, time.Second, 10*time.Second, nil),
)
pool, err := xclient.LoadCertPool("internal-ca.pem") // 自签证书入池
_ = pool
```

## 签名
`go doc -all github.com/gomooth/pkg/http/xclient`
