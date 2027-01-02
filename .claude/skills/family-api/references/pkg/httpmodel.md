# pkg/http/httpmodel

通用请求/响应模型：`SearchRequest`（offset 分页 + sort 排序串）、`CursorSearchRequest`（游标分页）、`DayStatRequest`（日统计区间）、`ResponseModel`（ID/createdTime/updatedTime 响应基础字段，`copy` 标签对齐模型字段）。

## 何时用 / 何时不用

列表/搜索类接口的入参模型直接嵌入 `SearchRequest`（`form` 绑定 offset/limit/sort），出参 DTO 嵌入 `ResponseModel`——与 `dbquery.WithOffsetPage`/`WithSorts`、`restful` 分页响应头一一衔接。游标场景用 `CursorSearchRequest`（`after`/`limit`，对应 `pager.CursorPage`）。响应构造在 `pkg/http/restful` 篇。

## 陷阱

- `SearchRequest.Sort` 格式同旧版：`+`/空 正序、`-` 倒序、`*` 自定义；字段须在后端排序白名单内，否则被静默跳过（见 dbquery 篇陷阱）。
- `DayStatRequest` 起止都为空时默认取当周（`StatAtRangeOrLastWeek` 系列方法）。

## 最小示例

```go
type UserSearchRequest struct {
    httpmodel.SearchRequest
    Name string `form:"name"`
}
var in UserSearchRequest
_ = ctx.ShouldBindQuery(&in)

type UserResponse struct {
    httpmodel.ResponseModel
    Name string `json:"name"`
}
```

## 签名
`go doc -all github.com/gomooth/pkg/http/httpmodel`
