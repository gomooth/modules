package config

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestEnabledDrivers 驱动集合来自 [data.persistent.connects] 的 type 声明：
// 取值归一化（去空白、小写）后入集，未填 type 的连接不计；HasDriver 同口径比对。
func TestEnabledDrivers(t *testing.T) {
	cfg := &ProjectConfig{}
	cfg.Data.Persistent.Connects = []dBConnectConfig{
		{Name: "platform", Driver: "postgres", Dsn: "postgres://u:p@127.0.0.1:5432/a"},
		{Name: "biz", Driver: " MySQL ", Dsn: "u:p@tcp(127.0.0.1:3306)/b"},
		{Name: "bare"},
	}

	assert.Equal(t, map[string]bool{"postgres": true, "mysql": true}, cfg.EnabledDrivers())
	assert.True(t, cfg.HasDriver("postgres"))
	assert.True(t, cfg.HasDriver("POSTGRES"))
	assert.True(t, cfg.HasDriver(" mysql "))
	assert.False(t, cfg.HasDriver("sqlite"))
	assert.False(t, cfg.HasDriver(""))
}

// TestEnabledDrivers_Empty 未声明连接（或全部未填 type）时集合为空。
func TestEnabledDrivers_Empty(t *testing.T) {
	cfg := &ProjectConfig{}
	assert.Empty(t, cfg.EnabledDrivers())
	assert.False(t, cfg.HasDriver("postgres"))
}

// TestTestConfigDrivers 以测试档位加载主文件并取其中声明的驱动集合：配置声明
// 即结果，不读进程环境变量、不落全局配置。夹具最小化（覆盖层缺失按未提供跳过）。
func TestTestConfigDrivers(t *testing.T) {
	dir := t.TempDir()
	main := writeCfg(t, dir, "config.toml", `
[app]
secret = "s"

[[data.persistent.connects]]
name = "platform"
type = "postgres"
dsn = "postgres://u:p@127.0.0.1:5432/a"

[[data.persistent.connects]]
name = "biz"
type = "mysql"
dsn = "u:p@tcp(127.0.0.1:3306)/b"
`)

	drivers, err := TestConfigDrivers([]string{main})
	require.NoError(t, err)
	assert.Equal(t, map[string]bool{"postgres": true, "mysql": true}, drivers)
}

// TestTestConfigDrivers_Empty 主文件未声明任何连接时返回空集，不报错。
func TestTestConfigDrivers_Empty(t *testing.T) {
	dir := t.TempDir()
	main := writeCfg(t, dir, "config.toml", "[app]\nsecret = \"s\"\n")

	drivers, err := TestConfigDrivers([]string{main})
	require.NoError(t, err)
	assert.Empty(t, drivers)
}

// TestTestConfigDrivers_FileMissing 主文件缺失如实报错，不静默当空集。
func TestTestConfigDrivers_FileMissing(t *testing.T) {
	_, err := TestConfigDrivers([]string{filepath.Join(t.TempDir(), "absent.toml")})
	require.Error(t, err)
}
