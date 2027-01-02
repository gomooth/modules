# framework/dbquery

查询规格构建：`IQuery`（过滤 + 排序 + 分页三维）应用到 `*gorm.DB`；一套 `Build`/`Apply*` 覆盖 offset 与游标两种分页。排序意图（`ISortSpec`，用户要什么）与排序约束（`SortMapping` 白名单，后端允许什么）解耦。

## 何时用 / 何时不用

配合 `dbrepo.NewSearcher` 使用（searcher 内部即 `dbquery.Build`），一般不直接调 `Build`。与 `dbrepo` 的边界：dbquery 是「查询规格 → SQL 片段」，dbrepo 是「执行 + DAO/Searcher」；searcher 覆盖不到的访问（distinct/聚合、批量清洗写入）落原始 gorm（约定见 `.claude/rules/repository-standard.md`，完整选项见本篇 `go doc`）。

## 陷阱

- `WithSorts` 传入的字段不在 `SortMapping` 白名单时，非严格模式（默认）Warn 后跳过；用户排序全部被跳过时**回退缺省排序**（`WithDefaultSort` 指定项或 `id DESC`），不会出现无序查询。用 `WithSortFields`/`WithSortKeyMap` 显式注册白名单；要硬失败用 `WithStrictSort(true)`（未知排序字段 Build 报错）。
- 排序键列表是排序与游标的唯一真源：`ORDER BY` 同列只出现一次（重复指定按首个生效），游标 `WHERE` 的比较方向恒等于游标列在 `ORDER BY` 中的方向，`CursorPage.Direction` 退化为与排序方向的**校验**——方向矛盾时严格模式 Build 报错、非严格模式 Warn 一次并以排序为准（此时 Direction 不生效）。
- 游标列不在排序列表时作为末键 tie-breaker 补入，首批与后续批 `ORDER BY` 形态一致；游标列非排序首键时，严格模式在**后续批**报错（`must be the first sort key`），非严格模式不 Warn——id 自增 + `created_at` 排序是常见形态，但属非严格 keyset，结果对同值行不保证严格不漏页；要严格 keyset 开 `WithStrictSort(true)`。首批（游标值空）永不报严格错误。
- 游标列按**数据库列名**（`fields` 白名单解析值）与排序列表匹配，不是逻辑名；`fields` 值为空串视同未注册（跳过游标条件并 Warn）。
- 游标首批必须传空串：`CursorPage.Value` 为 `"0"` 这类非空值会被当作有效游标，产生 `id < '0'`/`id > '0'` 的空结果（`ApplyPage` 以 `len(Value)>0` 判是否加游标条件）。
- `WithCursorPage` 的 `column` 必须在 `fields` 白名单中，否则跳过游标条件并 Warn（严格排序模式下同样只 Warn——白名单是注入防线，不随排序模式升级为错误）。
- 首批与后续批的 `Direction` 必须一致：tie-breaker 方向由每次调用的 `Direction` 派生，首批零值 After、后续批 Before 会使两页 `ORDER BY` 形态不同。
- 首批补入 tie-breaker 后排序是多键（如 `ORDER BY created_at DESC,id DESC`），需复合索引 `(created_at, id)` 才免 filesort；只建单列索引时大数据量翻页会退化。
- 无排序上下文的查询（无 `WithSortMapping` 且无用户排序）走游标时保持旧行为：游标列按 `Direction` 自排、不与排序键对齐；`ApplyPage` 独立调用同理。
- `WithDefaultSort` 的字段必须已注册进白名单，否则回退硬编码 `id DESC`。

## 最小示例

```go
sm := dbquery.NewSortMapping(
    dbquery.WithSortFields("id", "created_at"),
    dbquery.WithSortKeyMap(map[string]string{"time": "created_at"}),
    dbquery.WithDefaultSort("id", "DESC"),
)
q := dbquery.NewQuery(filter,
    dbquery.WithSorts("-created_at"),            // 旧版同款格式：+正序 / -倒序
    dbquery.WithOffsetPageMax(0, 20, pager.MaxPageSize),
)
rows, total, err := searcher.Paginate(ctx, q) // searcher 内部按 sm 构建查询
```

## 高频签名

```go
func NewQuery[F any](filter F, opts ...func(*queryOption[F])) IQuery[F]
func Build[F any](db *gorm.DB, q IQuery[F], opts ...BuildOption[F]) (*gorm.DB, error)
func ApplyFilter[F any](db *gorm.DB, q IQuery[F], transfer func(*F, *gorm.DB) *gorm.DB) *gorm.DB
func ApplySort(db *gorm.DB, spec ISortSpec, mapping *SortMapping) (*gorm.DB, error)
func ApplyPage(db *gorm.DB, page IPageSpec) *gorm.DB
func ApplyPreloads(db *gorm.DB, preloads []string) *gorm.DB
func WithSorts[F any](sort string) func(*queryOption[F])
func WithSortFields(field string, others ...string) func(*SortMapping)
func WithSortKeyMap(mapping map[string]string) func(*SortMapping)
func WithDefaultSort(field string, dir ...string) func(*SortMapping)
func WithStrictSort(strict bool) func(*SortMapping)
func WithOffsetPage[F any](start, limit int) func(*queryOption[F])
func WithOffsetPageMax[F any](start, limit, maxLimit int) func(*queryOption[F])
func WithCursorPage[F any](cursorPage pager.CursorPage, column string, fields map[string]string) func(*queryOption[F])
func WithPreloads[F any](preload string, others ...string) func(*queryOption[F])
func WithSortMapping[F any](m *SortMapping) BuildOption[F]
func WithSkipPage[F any]() BuildOption[F]
func NewSortMapping(opts ...func(*SortMapping)) *SortMapping
func (m *SortMapping) Resolve(field string) (column string, ok bool)
func (m *SortMapping) DefaultSortKey() (column string, desc bool)
func CursorPageOf[F any](q IQuery[F]) *CursorPageSpec
```

## 签名
`go doc -all github.com/gomooth/framework/dbquery`
