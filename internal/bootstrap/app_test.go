package bootstrap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
)

// TestReloadConfigNoChangeSilent 重载无变化静默：候选配置与当前生效配置深度
// 相等时不 Swap、不输出重载日志——轮询器与 watcher 双触发同一份内容时只出
// 一条重载日志。落盘可热段新值后同一路径重载照常 Swap 生效（静默只对
// 「无变化」成立，不得吞掉真变更）。
func TestReloadConfigNoChangeSilent(t *testing.T) {
	dir := t.TempDir()
	mainFile := filepath.Join(dir, "config.toml")
	// env 显式 local：免出厂密钥拦截路径干扰
	base := "[app]\nenv = \"local\"\nname = \"base\"\n"
	require.NoError(t, os.WriteFile(mainFile, []byte(base), 0o644))
	// 改包级生效配置（Swap）的用例收尾复位，保证复跑幂等
	t.Cleanup(func() { config.Swap(&config.ProjectConfig{}) })

	opts := config.LoadOptions{DisableDotenv: true}
	loaded, err := config.Load([]string{mainFile}, opts)
	require.NoError(t, err)
	config.Swap(loaded.Config)
	before := config.Current()

	buf := captureDefaultLog(t)

	// 同一份内容重载：返回 nil、不 Swap（指针不变）、无重载日志
	require.NoError(t, reloadConfig([]string{mainFile}, opts))
	assert.Same(t, before, config.Current(), "无变化重载不得 Swap")
	assert.NotContains(t, buf.String(), "config reloaded", "无变化重载应静默")

	// 落盘可热段（app.name）新值再重载：指针变（有变化才 Swap）、有重载日志
	changed := strings.Replace(base, `name = "base"`, `name = "changed"`, 1)
	require.NotEqual(t, base, changed, "基线应含待改的展示名")
	require.NoError(t, os.WriteFile(mainFile, []byte(changed), 0o644))
	require.NoError(t, reloadConfig([]string{mainFile}, opts))
	assert.NotSame(t, before, config.Current(), "有变化重载应 Swap")
	assert.Equal(t, "changed", config.Current().App.Name, "可热段变更应随重载生效")
	assert.Contains(t, buf.String(), "config reloaded", "有变化的重载应输出完成日志")
}
