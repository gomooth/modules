# pkg/http/restful

RESTFul 标准响应生成器：`NewResponse(ctx, opts...)` 返回 `IResponse`——资源 CRUD（`Retrieve`/`Post`/`Put`/`Patch`/`Delete`）、列表（`ListWithPagination`/`ListWithCursor`/`ListWithMoreFlag`/`TableWithPagination`）、消息与错误（`WithMessage`/`WithError`/`WithErrorData`）、`SetHeader`。分页/游标经 `Link`/`Pagination-Info`/`More-Resource`/`Next-Cursor` 等标准响应头输出；错误码同落 `Error-Code` 头与响应体 `code` 字段。

## 何时用 / 何时不用

controller 层所有响应出口统一走本包（面层经薄壳自动装配）；错误消息词条翻译经 `WithResponseErrorMsgHandler` 接入 lang 机制，错误码体系在 xerror（见 xerror 篇）。响应体模型用 `httpmodel.ResponseModel` 承载基础字段。

## 陷阱

- `SetHeader` 默认仅允许 `X-` 前缀的自定义头（RFC 6648），放行任意头用 `WithResponseRelaxedHeaders`。
- `WithResponseShowXCode` 无参调用会 panic（防白名单语义歧义）；设白名单后未列出的错误码一律展示通用 "Internal Server Error"，恢复全展示用 `WithResponseShowAllXCode`。
- 非 xerror 错误默认不回显原始信息（防内部细节泄露）；调试环境可 `WithResponseDebugError(true)`。
- 语言协商缺省走 `Accept-Language` 标准头。

## 最小示例

```go
rr := restful.NewResponse(ctx, restful.WithResponseDefaultLanguage(language.Chinese))
switch {
case wantList:
    rr.ListWithPagination(total, items)      // 分页头 + 数据
case wantOne:
    rr.Retrieve(entity)
default:
    rr.WithError(err)                        // 错误码 + 词条化消息
}
_ = rr.SetHeader("X-Request-Id", rid)
```

## 签名
`go doc -all github.com/gomooth/pkg/http/restful`
