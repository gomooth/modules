# framework/dberror

按驱动错误类型识别数据库约束冲突：唯一（`IsDuplicateEntry`）、外键（`IsForeignKeyViolation`）、非空（`IsNotNullViolation`），覆盖 MySQL / PostgreSQL / SQLite（modernc 纯 Go）。

## 何时用 / 何时不用

DAO/Service 拿到 gorm 错误后要区分「唯一冲突 → 业务错误码（重复提示/409）」时用，不要自行解析驱动错误串或错误码。与 `xerror` 的分工：本包只做「数据库错误 → 布尔分类」，业务错误的构造与错误码体系在 xerror（见 xerror 篇）。

## 陷阱

- SQLite 分支断言 modernc.org/sqlite 错误类型（纯 Go，无构建约束）；换用其他 SQLite 驱动（如 mattn）时分类不识别。
- 外键/非空识别在「迁移禁建外键、关联仅存 id 软引用」的库形里很少触发，能力保留给手工建 FK 的库。

## 最小示例

```go
if err := userDAO.Create(ctx, rec); err != nil {
    if dberror.IsDuplicateEntry(err) {
        return errAccountDuplicate // 映射业务「重复」错误码
    }
    if dberror.IsNotNullViolation(err) {
        return errFieldRequired
    }
    return err
}
```

## 签名
`go doc -all github.com/gomooth/framework/dberror`
