---
paths:
  - "/modules/*/internal/dao/**"
  - "/modules/*/internal/model/**"
  - "/modules/*/internal/attr/**"
  - "/modules/*/internal/filter/**"
---

# Repository 层开发规则

## 目录结构（模块内）

```
modules/<模块>/internal/
├── model/                 # 表实体和视图实体（DDL 权威：迁移读同一份模型）
├── dao/                   # 数据访问对象
├── cache/                 # 缓存层
├── attr/                  # 业务属性类型（枚举）
└── filter/                # 列表查询过滤器
```

跨库共享类型放模块 `facade.go` 契约（只读服务）。平台级持久化（failedstore/langstore）在 `internal/store/`，模板用户不新增。

## 数据库设计约定

1. 表名均为实体复数形式（如 `users`, `langs`, `failed_jobs`）
2. 每张表除自增 `id` 外，按顺序包含 `created_at, updated_at, deleted_at` 三个显式字段（不嵌入 `gorm.Model`，便于加 comment/可移植 tag），放在字段末尾
3. 表间关联仅存外部表 id 做软引用（DDL 零外键，迁移入口校验放行）
4. 索引一律 **gorm 自动命名**（`gorm:"index"` / `gorm:"uniqueIndex"`）——sqlite 索引名为库级全局，显式命名跨表撞名；组合唯一索引用 tag 分组（如 `gorm:"uniqueIndex:uk_genre_user"` 指定同组名）
5. 所有表必须考虑索引建立和查询索引优化
6. gorm tag 保持驱动可移植：不写裸 `type:INT(11) UNSIGNED` / `on update current_timestamp`（MySQL 专属 DDL 破坏 sqlite 开箱）；字段语义用 `primaryKey`/`not null;default:current_timestamp` 等语义 tag
7. 表示是否等二义性的字段类型为 `tinyint(1) unsigned NOT NULL`
8. 表示枚举的字段类型为 `tinyint(2) NOT NULL`
9. 时间列一列一义：`updated_at` 只承载行内容最后修改时间；其余时间语义一律按自身语义命名独立列承载（如配置变更时刻列 `config_changed_at`），迁移回填 `= updated_at`，按时间判断变更的逻辑一律读对应语义列（机理见 `docs/notes.md`「常见陷阱」）

## 迁移所有权（分布式）

表的所有者（模块/平台 store）经 `registry.RegisterMigration` 自登记 AutoMigrate——模型即 DDL 权威，无迁移侧副本；统一走 `database.AutoMigrateWithComment`（禁外键、索引自动命名、sqlite 可移植 tag，见上文「数据库设计约定」）。两轨并存——具名版本化迁移的登记、命名与所有权见 [versioned-migrations.md](versioned-migrations.md)。

## model — 实体模型

1. 每张表一个文件，文件名 `snake_case`，表名的单数形式（如 `表user_login_logs` -> `user_login_log`）
2. 显式声明 `ID/CreatedAt/UpdatedAt/DeletedAt` 四字段（不嵌入 `gorm.Model`）：`ID` 居首、后空一行，`CreatedAt` 三字段按序放字段末尾、前空一行；视图实体嵌入基础实体
3. 列名不同时标注 `gorm:"column:xxx"`，表名不同时实现 `TableName()`
4. 枚举字段用 `attr` 业务类型（如 `Gender`、`OpenAPPState`），不用原生 `int8`/`string`
5. 可选时间用 `*time.Time`；模型可含业务方法（如 `HasPassword()`），但不含 DAO 操作，方法一律值接收者（与 `TableName()` 同口径，值/指针两种调用形态均可直接调）

## attr — 业务属性类型


1. 每个业务概念一个文件
2. 自定义类型 + `iota` 常量，负值用 `iota - N` 偏移
3. 必须实现 `String()` 返回中文文本，内部 map 命名 `_xxxTitleMap`
4. 必须提供 `ParseXxx(val int8) (Xxx, error)` 安全解析；字符串解析提供 `NewXxx(str) Xxx`

## filter — 过滤器

1. 零值表示"不筛选"；仅当零值本身有查询意义时用指针（如 `*int`、`*attr.OpenAPPState`）
2. 批量 ID 用 `IDs []uint`；模糊匹配字段名加 `Like` 后缀
3. 必须提供数据库表中索引字段的过滤

## dao — DAO

- DAO 接口以 `I` 开头（`IUser`、`IVWUser`、`ILang`）
- 获取连接：`global.Database().Get(DBName())`（`DBName()` 为模块内连接名函数）
- 零实体的通用能力直接 import 家族包现成件（约束错误分类 `framework/dberror`、方言适配 `dbutil`、查询分页 `dbquery`/`dbrepo`、HTTP 工具 `pkg/`），模块 dao 承载带业务语义的数据访问

### 标准模式（推荐）

`dbrepo.IDAO[T]` + `dbrepo.ISearcher[T, F]`，适用于 CRUD + 列表查询：

```go
type vwUser struct {
    db       *gorm.DB
    dao      dbrepo.IDAO[model.VWUser]
    searcher dbrepo.ISearcher[model.VWUser, filter.User]
}

func NewVWUser() IVWUser {
    db, err := global.Database().Get(DBName()) // DBName() 为模块内连接名函数
    if err != nil {
        return &vwUser{}
    }
    result := &vwUser{db: db} // 先持有 db，让 buildFilter/getSortMapping 可引用
    dao, err := dbrepo.NewDAO[model.VWUser](db)
    if err != nil {
        return &vwUser{}
    }
    searcher, err := dbrepo.NewSearcher[model.VWUser, filter.User](db,
        dbrepo.WithFilterTransfer[model.VWUser, filter.User](result.buildFilter),
        dbrepo.WithSortMapping[model.VWUser, filter.User](result.getSortMapping()),
    )
    if err != nil {
        return &vwUser{}
    }
    result.dao = dao
    result.searcher = searcher
    return result
}
```

构造即持有 `db`/`dao`/`searcher` 三件；`NewXxx()` 取连接失败时返回零值 DAO（结构体零值，字段为 nil），方法开头判对应字段 nil——查询方法判 `searcher`、直写方法判 `db`/`dao`——返回带模块名的连接不可达错误。连接不可达的语义分工（如审计 Save 静默、List 报错）由各 DAO 接口注释声明。

### 原始模式

列表查询经 `ISearcher.Paginate/List`、单条经 `IDAO.First/FirstWith`；原始 `*gorm.DB` 承载 searcher 覆盖不到的访问（distinct/聚合、批量清洗写入、复杂事务）。Service 层一律经 DAO 访问数据。

### buildFilter

```go
func (u *vwUser) buildFilter(filter *filter.User, db *gorm.DB) *gorm.DB {
    if db == nil {
        db = u.db.Model(model.VWUser{})  // 必须，保证 Count 查询正确
    }
    if v := filter.AccountLike; len(v) > 0 {
        db = db.Where("account LIKE ? "+database.LikeEscapeClause, "%"+database.EscapeLike(v)+"%")
    }
    if v := filter.State; v != nil {      // 指针：v != nil，不判断 *v
        db = db.Where("state = ?", v)
    }
    if v := filter.IDs; len(v) > 0 {
        db = db.Where("id in (?)", v)
    }
    return db
}
```

字符串判空用 `len(v) > 0`，不用 `!= ""`。模糊匹配在 DAO 层拼接 `%`。

### getSortMapping

```go
func (u *vwUser) getSortMapping() *dbquery.SortMapping {
    return dbquery.NewSortMapping(
        dbquery.WithSortKeyMap(map[string]string{
            "created_at":   "created_at",
            "created_time": "created_at",  // 前端别名
        }),
        dbquery.WithDefaultSort("created_at"),  // 默认 DESC，需 ASC 传第二参数
    )
}
```

### DAO 错误处理

使用 `xerror` + `xcode` 组合区分错误类型：

```go
// 参数错误
return nil, xerror.NewXCode(xcode.DBRequestParamError)

// 记录不存在
return nil, xerror.NewXCode(xcode.DBRecordNotFound)

// 数据库操作失败
return nil, xerror.WrapWithXCode(err, xcode.DBFailed)
```

GORM 错误判断模式：

```go
if err := db.First(&record).Error; err != nil {
    if errors.Is(err, gorm.ErrRecordNotFound) {
        return nil, xerror.WithXCode(xcode.DBRecordNotFound)
    }
    return nil, xerror.WrapWithXCode(err, xcode.DBFailed)
}
```

所有错误都必须被处理：用 `xerror.Wrap` 给用户友好提示，或通过日志记录，或用 `_` 拦截。**只有完全不需要关注的错误才能用 `_`**。

### 自定义查询模板

1. 参数校验 → `xcode.DBRequestParamError`
2. 构建查询 → 必须 `u.db.WithContext(ctx)`
3. 错误处理：`gorm.ErrRecordNotFound` → `xcode.DBRecordNotFound`，其他 → `xerror.WrapWithXCode(err, xcode.DBFailed)`

### 事务

```go
return u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
    // 事务内一律用 tx（连接与回滚都由它承载）
    // 错误都 xerror.WrapWithXCode(err, xcode.DBFailed) 包装返回
})
```

也支持 `dbrepo.RunInTx(ctx, u.db, fn)`，自动处理嵌套 Savepoint。

跨多次 DAO 写入的原子化用事务经 ctx 携带：service 层 `database.WithTx(ctx, "<连接名>", fn)` 开事务，DAO 经私有 `conn(ctx)` 认领——同名加入（嵌套不重开、内层错误随外层回滚）、异名报配置错误交人工裁决、无事务走连接池：

```go
func conn(ctx context.Context) (*gorm.DB, error) {
    tx, name, ok := database.TxFromContext(ctx)
    if !ok {
        return Conn()
    }
    if name != DBName() {
        return nil, xerror.New("order dao: transaction connection mismatch")
    }
    return tx, nil
}
```

机制、service 侧形态与 facade 只读边界见 `docs/architecture.md`「事务经 ctx 携带」。

### 敏感数据原子操作

货币、余额等敏感数据必须用原子操作防止并发竞态：

```go
// 方式一：DB 函数运算（推荐，适合增减场景）
tx.Model(&platform.Wallet{}).Where("user_id = ?", userID).
    Update("balance", gorm.Expr("balance + ?", amount))

// 方式二：乐观锁（适合先读后改场景）
result := tx.Model(&platform.Wallet{}).
    Where("user_id = ? AND balance = ?", userID, oldBalance).
    Update("balance", newBalance)
if result.RowsAffected == 0 {
    return xerror.New("余额已变更，请重试")
}
```

### IDAO / ISearcher 方法速查

**IDAO**：`Create` / `Creates` / `Save` / `First` / `FirstWith` / `Delete`(软) / `Remove`(硬) / `Update`(指定字段) / `WithTx`

**ISearcher**：`FindAll` / `List`(无总数) / `Paginate`(有总数) / `ListByCursor` / `Find` / `FirstWith` / `CountBy` / `ExistsBy` / `WithTx`

完整用法、选项与已知陷阱见 `.claude/skills/family-api/`（dbquery/dbrepo 篇）。

## 依赖方向

`dao → model, attr, filter`（不反向依赖）。获取连接：`global.Database().Get(DBName())`（`DBName()` 为模块内连接名函数）
