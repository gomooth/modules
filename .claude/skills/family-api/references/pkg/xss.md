# pkg/http/xss

XSS 过滤策略常量与 bluemonday 策略工厂：`PolicyNone`（不过滤）/`PolicyStrict`（滤所有 HTML）/`PolicyUGC`（滤不安全元素，保留安全标签），`DefaultStrictPolicy`/`DefaultUGCPolicy` 返回底层策略。

## 何时用 / 何时不用

为本包策略常量选型后经 `middleware.XSSFilter` 挂载生效（全局策略、路由策略、字段策略三层，见 middleware 篇）；本包不直接处理请求体。UGC 富文本字段选 `PolicyUGC`，纯文本字段选 `PolicyStrict`，回调/下载直通类路由选 `PolicyNone`。

## 陷阱

暂无记录。

## 最小示例

```go
// 过滤入口在中间件层：
r.Use(middleware.XSSFilter(
    middleware.WithXSSGlobalPolicy(xss.PolicyStrict),
    middleware.WithXSSGlobalFieldPolicy(xss.PolicyUGC, "content", "details"),
))
_ = xss.DefaultUGCPolicy() // 需要底层策略时取用
```

## 签名
`go doc -all github.com/gomooth/pkg/http/xss`
