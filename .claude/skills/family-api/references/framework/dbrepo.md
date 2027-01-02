# framework/dbrepo

数据访问执行层：`NewDAO`（通用 CRUD）、`NewSearcher`（列表/分页/游标/聚合查询）、`RunInTx`（事务，嵌套自动 Savepoint）。用法约定与零值 DAO 形态见 `.claude/rules/repository-standard.md`；查询规格构建见 dbquery 篇。

## 何时用 / 何时不用

模块 DAO 的缺省底座：单条走 `IDAO.First/FirstWith`，列表走 `ISearcher.Paginate/List/ListByCursor`，计数/存在走 `CountBy/ExistsBy`。与原始 gorm 的边界：searcher/DAO 覆盖不到的访问（distinct/聚合、批量清洗写入、复杂事务组装）才落原始 `*gorm.DB`。缓存回源回调里调的也是 searcher，缓存决策在 dbcache。

## 陷阱

- searcher 构造必须传 `WithSortMapping`：缺省 `NewSortMapping()` 白名单为空，用户排序会被 dbquery 非严格模式全部跳过（仅 Warn）、静默丢排序。
- `RunInTx` panic 时 Rollback 后 re-panic（由上层恢复）；嵌套调用自动 Savepoint，成功 RELEASE、失败回滚到本层锚点后释放。
- `Paginate` 返回的 total 为 `uint`，与响应模型的 `int64` 总数字段对接时需显式转换。
- `ListByCursor` 无更多数据时游标为空串；游标值提取函数经 `WithCursorExtractor` 注入。

## 最小示例

```go
searcher, err := dbrepo.NewSearcher[User, UserFilter](db,
    dbrepo.WithSortMapping[User, UserFilter](sm),
    dbrepo.WithFilterTransfer[User, UserFilter](applyFilter),
)
users, total, err := searcher.Paginate(ctx, q)
err = dbrepo.RunInTx(ctx, db, func(tx *gorm.DB) error {
    return userDAO.WithTx(tx).Update(ctx, id, rec, "name") // 显式声明更新字段
})
```

## 高频签名

```go
func NewDAO[T any](db *gorm.DB, opts ...DAOOption) (IDAO[T], error)
func NewSearcher[M any, F any](db *gorm.DB, opts ...SearcherOption[M, F]) (ISearcher[M, F], error)
func RunInTx(ctx context.Context, db *gorm.DB, fn func(tx *gorm.DB) error) error
// IDAO[T]：Create / Creates / Save / First / FirstWith / Delete / Remove / Update / WithTx
// ISearcher[M,F]：FindAll / List / Paginate / ListByCursor / Find / FirstWith / CountBy / ExistsBy / WithTx
func WithSortMapping[M any, F any](m *dbquery.SortMapping) SearcherOption[M, F]
func WithFilterTransfer[M any, F any](transfer func(f *F, db *gorm.DB) *gorm.DB) SearcherOption[M, F]
func WithCursorExtractor[M any, F any](fn func(*M) string) SearcherOption[M, F]
func WithBatchSize(size int) DAOOption
func WithPreload(preloads ...string) findOptionBuilder
func WithSelect(selects ...string) findOptionBuilder
// Paginate(ctx, q) ([]*M, uint, error)——total 为 uint
// ListByCursor(ctx, q) ([]*M, pager.Cursor, error)——无更多数据时游标为空串
```

## 签名
`go doc -all github.com/gomooth/framework/dbrepo`
