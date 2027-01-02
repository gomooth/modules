package database

import (
	"context"

	"gorm.io/gorm"
)

// 事务经 ctx 携带的机制：调用方经 WithTx 开事务，DAO 层经 TxFromContext
// 认领 ctx 里同连接名的事务——ctx 有同名 tx 就加入（嵌套不重开），没有就各自走
// 连接池。事务与连接名成对存放：不同模块若配置了不同 db_connect，DAO 取不到
// （或报错）而不是误加入别人的事务，把写入落到事务外。
//
// 约定见 docs/architecture.md「事务经 ctx 携带」；模块侧的认领入口是各自 dao 包的
// conn(ctx)（异名报配置错误，同名返回 tx，无 tx 走连接池）。机制允许同一连接名
// 下的模块共事务，跨模块写仍不是模板开的口子（facade 只读契约不变）。

// txKey ctx 键（私有非导出类型，杜绝跨包伪造）。
type txKey struct{}

// txInContext 事务与它的连接名。
type txInContext struct {
	tx   *gorm.DB
	name string
}

// WithTx 在事务里执行 fn：ctx 已带同名事务则直接加入（嵌套不重开——内层错误
// 沿 gorm 的返回路径让外层一起回滚）；否则按连接名开新事务，并把事务与连接名
// 放进传给 fn 的 ctx。连接不可达时返回取连接的错误，fn 不执行。
func WithTx(ctx context.Context, name string, fn func(ctx context.Context) error) error {
	if tx, ok := ctx.Value(txKey{}).(*txInContext); ok && tx != nil && tx.name == name {
		return fn(ctx)
	}
	db, err := Get(name)
	if err != nil {
		return err
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(context.WithValue(ctx, txKey{}, &txInContext{tx: tx, name: name}))
	})
}

// TxFromContext 取 ctx 里携带的事务与连接名；ctx 未在 WithTx 内时 ok 为 false。
func TxFromContext(ctx context.Context) (tx *gorm.DB, name string, ok bool) {
	if v, has := ctx.Value(txKey{}).(*txInContext); has && v != nil {
		return v.tx, v.name, true
	}
	return nil, "", false
}
