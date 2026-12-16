package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestServerPortSplit 验证 [server.user]/[server.admin]/[server.openapi] 三端口配置拆分
// （[server.http] 拆为用户端与管理端，鉴权独立）。
func TestServerPortSplit(t *testing.T) {
	toml := `
[server.resource]
host = "https://res.test"
path = "storage/public"

[server.user]
addr = "0.0.0.0:8000"
host = "http://u.test"
[server.user.session]
db = 10

[server.admin]
addr = "0.0.0.0:8001"
host = "http://a.test"
[server.admin.session]
db = 11

[server.openapi]
addr = "0.0.0.0:8002"
`
	cnf, _, err := ParseConfig([]byte(toml))
	require.NoError(t, err)

	assert.Equal(t, "0.0.0.0:8000", cnf.Server.User.Addr)
	assert.Equal(t, "http://u.test", cnf.Server.User.Host)
	assert.Equal(t, 10, cnf.Server.User.Session.DB)

	assert.Equal(t, "0.0.0.0:8001", cnf.Server.Admin.Addr)
	assert.Equal(t, 11, cnf.Server.Admin.Session.DB)

	assert.Equal(t, "0.0.0.0:8002", cnf.Server.OpenAPI.Addr)

	// 静态资源为端口共享段（不再挂在任一端口下）
	assert.Equal(t, "https://res.test", cnf.Server.Resource.Host)
	assert.Equal(t, "storage/public", cnf.Server.Resource.Path)
}

func TestHTTPCacheConfigParse(t *testing.T) {
	raw := `
[server.user.cache]
enabled = true
addr = "127.0.0.1:6379"
auth = "pw"
db = 4
default_ttl = 120

[[server.user.cache.rules]]
path = "/user/account/users/:id"
ttl = 30
skip_query = ["v", "_t"]

[[server.user.cache.rules]]
path = "/user/account/ping"
by_user = false
scope = "public"

[server.admin.cache]
enabled = true

[server.openapi.cache]
enabled = true
addr = "127.0.0.1:6380"
db = 9
default_ttl = 900
`
	cnf, _, err := ParseConfig([]byte(raw))
	require.NoError(t, err)

	user := cnf.Server.User.Cache
	assert.True(t, user.Enabled)
	assert.Equal(t, "127.0.0.1:6379", user.Addr)
	assert.Equal(t, "pw", user.Password)
	assert.Equal(t, 4, user.DB)
	assert.Equal(t, 120, user.DefaultTTL)
	require.Len(t, user.Rules, 2)

	assert.Equal(t, "/user/account/users/:id", user.Rules[0].Path)
	assert.Equal(t, 30, user.Rules[0].TTL)
	assert.Equal(t, []string{"v", "_t"}, user.Rules[0].SkipQuery)
	assert.Nil(t, user.Rules[0].ByUser)
	assert.True(t, user.Rules[0].ByUserEnabled())
	assert.False(t, user.Rules[0].IsPublic())

	assert.Equal(t, "/user/account/ping", user.Rules[1].Path)
	assert.Equal(t, 0, user.Rules[1].TTL)
	assert.Empty(t, user.Rules[1].SkipQuery)
	assert.Equal(t, HTTPCacheScopePublic, user.Rules[1].Scope)
	assert.False(t, user.Rules[1].ByUserEnabled())
	assert.True(t, user.Rules[1].IsPublic())

	assert.True(t, cnf.Server.Admin.Cache.Enabled)

	openapi := cnf.Server.OpenAPI.Cache
	assert.True(t, openapi.Enabled)
	assert.Equal(t, "127.0.0.1:6380", openapi.Addr)
	assert.Equal(t, 9, openapi.DB)
	assert.Equal(t, 900, openapi.DefaultTTL)
}

// TestShutdownTimeoutFallsBackToDefault [server].shutdown_timeout 缺省守护：
// 未配置或 <=0 取 10 秒（docs/configuration.md「端口优雅关停超时」节锚）。
func TestShutdownTimeoutFallsBackToDefault(t *testing.T) {
	toml := `
[server]
    [server.user]
    addr = "0.0.0.0:8000"
`
	cnf, _, err := ParseConfig([]byte(toml))
	require.NoError(t, err)
	assert.Equal(t, 0, cnf.Server.ShutdownTimeoutSeconds) // 原样透传，不落缺省
	assert.Equal(t, 10*time.Second, cnf.ShutdownTimeout())

	cnf.Server.ShutdownTimeoutSeconds = 0
	assert.Equal(t, 10*time.Second, cnf.ShutdownTimeout())
	cnf.Server.ShutdownTimeoutSeconds = -3
	assert.Equal(t, 10*time.Second, cnf.ShutdownTimeout())
	cnf.Server.ShutdownTimeoutSeconds = 30
	assert.Equal(t, 30*time.Second, cnf.ShutdownTimeout())
}
