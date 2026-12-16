package core

import (
	"github.com/eko/gocache/lib/v4/cache"

	"server-api/internal/global"
)

// stringCacheOverride 字符串缓存测试覆盖（非 nil 时 stringCacher 取覆盖——
// 平台 Cache 组件未启用形态下缓存路径同样可验证）。仅测试态写入：写与读
// 同用例同 goroutine 串行，无需锁。
var stringCacheOverride *cache.Cache[string]

// stringCacher 字符串缓存访问器（本包缓存读写统一入口）：覆盖非 nil 用覆盖，
// 否则取平台 StringCacheManager（未启用返回错误——调用方降级直查）。
func stringCacher() (*cache.Cache[string], error) {
	if stringCacheOverride != nil {
		return stringCacheOverride, nil
	}
	return global.StringCacheManager()
}

// SetStringCacheOverrideForTest 设置/清除字符串缓存测试覆盖（nil=清除）。
// 调用方须以 t.Cleanup 复位，防跨用例残留。
func SetStringCacheOverrideForTest(c *cache.Cache[string]) {
	stringCacheOverride = c
}
