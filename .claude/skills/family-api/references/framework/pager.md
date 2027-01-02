# framework/pager

分页与排序参数原语：`CursorPage`（游标值/方向/条数）、`Sorter`/`ParseSorts`（"+name,-created_at,*custom" 同款格式）、`ParsePage`（page/pageSize → offset/limit 换算，越界返回 `ErrPageOutOfRange`）、`SanitizePageSize`（页大小钳到 [1, MaxPageSize]）、缺省页大小 `DefaultPageSize` 与上限 `MaxPageSize`。

## 何时用 / 何时不用

请求模型（`pkg/http/httpmodel.SearchRequest` 等）到 `dbquery` 查询规格之间解析/钳制分页排序参数时用；page/pageSize 请求形态的换算（缺省值与越界收敛）统一走 `ParsePage`，Start/Limit 形态直接 `dbquery.WithOffsetPage`；`CursorPage` 是 `dbquery.WithCursorPage` 与 `dbrepo.ListByCursor` 的游标入参。排序构建与校验在 `dbquery.SortMapping`，本包只管「解析 + 原语」。

## 陷阱

- `CursorDirection` 是**比较方向**：`CursorAfter` 取大于游标值（配 ASC 排序），`CursorBefore` 取小于（配 DESC 排序）；**缺省零值是 After**——DESC 缺省排序（如 `id DESC`）翻页必须显式传 `Direction: pager.CursorBefore`，否则 dbquery 非严格模式每页 Warn 一条且比较方向被纠正为 `<`（以排序为准），严格模式直接报错。首批与后续批的 Direction 必须一致（详见 dbquery 篇陷阱）。
- `CursorPage.Value` 为空串表示从头查；传 `"0"` 等非空值会被 dbquery 当作有效游标（详见 dbquery 篇陷阱）。
- `ParsePage(page, size, maxPage, maxSize)`：`maxPage<=0` 为无界模式、不查越界——`(page-1)*size` 的大页码可溢出 int（offset 变负查飞），调用方知道页上限就传 `maxPage`；`maxPage>0` 时 page<0 或 page>maxPage 返回 `ErrPageOutOfRange`（此时 offset/limit 均为 0），调用方映射业务码。`page==0` 视为第 1 页。
- `SanitizePageSize`：size <= 0 返回 `DefaultPageSize`（20），超过 `MaxPageSize`（500）截到 500。
- `ParseSorts` 的符号语义：`+`/空 正序、`-` 倒序、`*` 自定义复杂排序标识。

## 最小示例

```go
sorters := pager.ParseSorts("-created_at,name")
offset, limit, err := pager.ParsePage(in.Page, in.PageSize, 0, 0) // 无界模式：err 恒 nil
cur := pager.CursorPage{Value: "", Direction: pager.CursorBefore, Limit: limit} // 首批 Value 空串；DESC 排序翻页配 Before
```

## 签名
`go doc -all github.com/gomooth/framework/pager`
