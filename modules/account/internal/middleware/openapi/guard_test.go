package openapi

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	accountmw "server-api/modules/account/internal/middleware"
)

// TestGuardChainShape 组合单点链形态：缓存未启用时 Guard 与 GuardWithoutSign 均为
// 受保护标记 + SignDebug + 对应 Auth 件的三节链。
func TestGuardChainShape(t *testing.T) {
	setOpenAPICache(t, config.HTTPCacheConfig{})

	assert.Len(t, Guard(), 3, "缓存未启用时 Guard() 应为 ProtectedRouteMark+SignDebug+Auth 三节链")
	assert.Len(t, GuardWithoutSign(), 3, "GuardWithoutSign() 应为 ProtectedRouteMark+SignDebug+AuthWithoutSign 三节链")
}

// TestGuardChainMarksProtectedRoute 两条开放面鉴权链的首环均为 ProtectedRouteMark，
// 供引擎级匿名缓存件识别受保护路由。
func TestGuardChainMarksProtectedRoute(t *testing.T) {
	// 固定缓存关闭态：本地配置启用开放面缓存时 Guard() 链尾会挂缓存件并
	// 惰性建连，客户端条目残留在进程级登记表
	setOpenAPICache(t, config.HTTPCacheConfig{})

	want := reflect.ValueOf(accountmw.ProtectedRouteMark).Pointer()

	full := Guard()
	require.NotEmpty(t, full)
	assert.Equal(t, want, reflect.ValueOf(full[0]).Pointer(), "Guard() 首环应为 ProtectedRouteMark")

	light := GuardWithoutSign()
	require.NotEmpty(t, light)
	assert.Equal(t, want, reflect.ValueOf(light[0]).Pointer(), "GuardWithoutSign() 首环应为 ProtectedRouteMark")
}
