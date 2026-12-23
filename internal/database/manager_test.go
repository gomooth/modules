package database

import (
	"sync"
	"testing"

	"github.com/gomooth/framework/dbutil/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// TestGetUnknownName 验证未注册的连接名返回 error。
func TestGetUnknownName(t *testing.T) {
	_, err := Get("not-registered")
	assert.Error(t, err)
}

// TestManagerConcurrentAccess 验证 Get/List 与 Register/Unregister/CloseAll
// 并发时无数据竞争、无 runtime fatal（-race 下运行）。
// 历史缺陷：dbs 为无锁普通 map，/readyz 与 Release 的 CloseAll
// 并发时可触发 "concurrent map read and map write"。
func TestManagerConcurrentAccess(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, Register("race-t1", db))
	require.NoError(t, Register("race-t2", db))
	t.Cleanup(func() { _ = CloseAll() })

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for range 1000 {
			_, _ = Get("race-t1")
			_ = List()
		}
	}()
	go func() {
		defer wg.Done()
		for range 500 {
			_ = Unregister("race-t2")
			_ = Register("race-t2", db)
		}
	}()
	go func() {
		defer wg.Done()
		_ = CloseAll()
	}()
	wg.Wait()
}

// TestCloseAllClears 验证 CloseAll 后连接清单清空。
func TestCloseAllClears(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, Register("clear-t", db))
	require.NoError(t, CloseAll())
	assert.Empty(t, List())
}
