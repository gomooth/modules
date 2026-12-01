package config

import (
	"testing"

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
	cnf, err := ParseConfig([]byte(toml))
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
