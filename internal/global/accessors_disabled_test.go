package global

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestAccessorsDisabledReturnError 全局组件禁用行为锚（docs/architecture.md
// 「全局组件访问」表）：Redis/Locker/Cache 未启用（实例未装配）时访问器返回
// 明确 error 而非 nil 实例——调用方未检查错误即用会 panic，这是 notes.md
// 「Cache 禁用但代码使用」陷阱的机制面。
func TestAccessorsDisabledReturnError(t *testing.T) {
	savedRedis, savedLocker, savedCache := _redisClient, _locker, _cacheManager
	_redisClient, _locker, _cacheManager = nil, nil, nil
	t.Cleanup(func() {
		_redisClient, _locker, _cacheManager = savedRedis, savedLocker, savedCache
	})

	client, err := RedisClient()
	assert.Nil(t, client)
	assert.Error(t, err, "Redis 禁用时 RedisClient 应返回明确错误")

	l, err := Locker()
	assert.Nil(t, l)
	assert.Error(t, err, "锁禁用时 Locker 应返回明确错误")

	c, err := StringCacheManager()
	assert.Nil(t, c)
	assert.Error(t, err, "缓存禁用时 StringCacheManager 应返回明确错误")
}
