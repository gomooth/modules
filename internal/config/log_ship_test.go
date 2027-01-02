package config

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/logger"
)

// TestExampleLogShipSectionParses 出厂 example 的 [app.log.ship] 段可解析且
// 缺省全关：example 不写 headers（行保持注释态，避免示例强制变量展开），
// enabled/endpoint/level 均为关闭或缺省形态，解析结果应为零值——开箱即用
// 不产生任何上报副作用。
func TestExampleLogShipSectionParses(t *testing.T) {
	// go test 的 CWD 是包目录，example 相对包目录两级向上
	raw, err := os.ReadFile("../../storage/config/config.example.toml")
	require.NoError(t, err, "example 配置文件应随仓存在")

	cnf, _, err := ParseConfig(raw)
	require.NoError(t, err, "出厂 example 应可解析")

	assert.Equal(t, logger.LogShipConfig{}, cnf.App.Log.Ship,
		"example 的 ship 段应为零值（缺省关、endpoint/level 空、headers 不配置）")
}

// TestParseConfigLogShipSection 手写 TOML 四键逐项解析：enabled/endpoint/level
// 与内联表 headers 的键值完整落位（headers 多键不丢）。
func TestParseConfigLogShipSection(t *testing.T) {
	raw := `
[app.log.ship]
enabled = true
endpoint = "x"
level = "warn"
headers = { Authorization = "Basic a", topic_id = "t" }
`
	cnf, _, err := ParseConfig([]byte(raw))
	require.NoError(t, err, "含 ship 段的配置应可解析")

	ship := cnf.App.Log.Ship
	assert.True(t, ship.Enabled)
	assert.Equal(t, "x", ship.Endpoint)
	assert.Equal(t, "warn", ship.Level)
	assert.Equal(t, map[string]string{"Authorization": "Basic a", "topic_id": "t"}, ship.Headers)
}
