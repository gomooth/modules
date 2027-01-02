package database

import (
	"context"
	"errors"
	"testing"

	"github.com/gomooth/framework/dbutil/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// setupTxDB 注册一个 :memory: 连接并建好 tx_items 表；返回连接句柄。
func setupTxDB(t *testing.T, name string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, Register(name, db))
	t.Cleanup(func() { _ = Unregister(name) })
	require.NoError(t, db.Exec("CREATE TABLE tx_items (id INTEGER PRIMARY KEY, name TEXT)").Error)
	return db
}

// countItems 数 tx_items 行数。
func countItems(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.Raw("SELECT COUNT(*) FROM tx_items").Scan(&n).Error)
	return n
}

// TestWithTx_RollsBackAllWrites fn 返回错误时，事务内全部写入一起回滚。
func TestWithTx_RollsBackAllWrites(t *testing.T) {
	db := setupTxDB(t, "tx-rollback")
	err := WithTx(context.Background(), "tx-rollback", func(ctx context.Context) error {
		tx, name, ok := TxFromContext(ctx)
		require.True(t, ok)
		require.Equal(t, "tx-rollback", name)
		require.NotNil(t, tx)
		require.NoError(t, tx.Exec("INSERT INTO tx_items (name) VALUES ('a')").Error)
		require.NoError(t, tx.Exec("INSERT INTO tx_items (name) VALUES ('b')").Error)
		return errors.New("boom")
	})
	assert.EqualError(t, err, "boom")
	assert.EqualValues(t, 0, countItems(t, db), "fn 报错后事务内写入必须全部回滚")
}

// TestWithTx_CommitsOnSuccess 成功路径写入落库。
func TestWithTx_CommitsOnSuccess(t *testing.T) {
	db := setupTxDB(t, "tx-commit")
	require.NoError(t, WithTx(context.Background(), "tx-commit", func(ctx context.Context) error {
		tx, _, ok := TxFromContext(ctx)
		require.True(t, ok)
		return tx.Exec("INSERT INTO tx_items (name) VALUES ('a')").Error
	}))
	assert.EqualValues(t, 1, countItems(t, db))
}

// TestWithTx_NestedJoinsSameName 同名嵌套不重开事务：内层报错沿外层一起回滚。
func TestWithTx_NestedJoinsSameName(t *testing.T) {
	db := setupTxDB(t, "tx-nested")
	sentinel := errors.New("inner boom")
	err := WithTx(context.Background(), "tx-nested", func(ctx context.Context) error {
		outerTx, _, ok := TxFromContext(ctx)
		require.True(t, ok)
		require.NoError(t, outerTx.Exec("INSERT INTO tx_items (name) VALUES ('outer')").Error)
		return WithTx(ctx, "tx-nested", func(inner context.Context) error {
			innerTx, _, ok := TxFromContext(inner)
			require.True(t, ok)
			require.NoError(t, innerTx.Exec("INSERT INTO tx_items (name) VALUES ('inner')").Error)
			return sentinel
		})
	})
	assert.ErrorIs(t, err, sentinel, "内层错误应原样冒泡给外层")
	assert.EqualValues(t, 0, countItems(t, db), "嵌套应共用同一事务，内层失败整体回滚")
}

// TestTxFromContext_NameRoundTrip 事务外的 ctx 不带 tx；事务内带回连接名。
func TestTxFromContext_NameRoundTrip(t *testing.T) {
	setupTxDB(t, "tx-ctx")
	tx, name, ok := TxFromContext(context.Background())
	assert.False(t, ok)
	assert.Nil(t, tx)
	assert.Empty(t, name)

	assert.NoError(t, WithTx(context.Background(), "tx-ctx", func(ctx context.Context) error {
		got, gotName, gotOK := TxFromContext(ctx)
		assert.True(t, gotOK)
		assert.Equal(t, "tx-ctx", gotName)
		assert.NotNil(t, got)
		return nil
	}))
}

// TestWithTx_UnknownConnectionDoesNotRunFn 连接名未注册：返回错误、fn 不执行、
// 事务不开（ Get 报错在开事务之前短路）。
func TestWithTx_UnknownConnectionDoesNotRunFn(t *testing.T) {
	ran := false
	err := WithTx(context.Background(), "tx-not-registered", func(ctx context.Context) error {
		ran = true
		return nil
	})
	assert.Error(t, err)
	assert.False(t, ran, "连接不可达时 fn 不得执行")
	for _, name := range List() {
		assert.NotEqual(t, "tx-not-registered", name)
	}
}
