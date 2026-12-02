// Package config_test 验证 GetConfigFilename 的副作用边界：显式本地路径
// 快速返回零副作用（不建目录不落盘）；空路径仍走 example 复制落盘
// （落盘语义回归锚点）。
package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
)

// chdirTmp 把进程 CWD 切到独立临时目录（隔离 storage 副作用），测试结束复位。
func chdirTmp(t *testing.T) string {
	t.Helper()

	orig, err := os.Getwd()
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.Chdir(orig) })

	tmp := t.TempDir()
	require.NoError(t, os.Chdir(tmp))
	return tmp
}

// TestGetConfigFilenameFastPathNoSideEffect 显式本地路径走快速路径：
// 原样返回且 CWD 下不产生任何 storage 目录（查询零副作用——历史缺陷是
// 无条件先执行 storage.Disk("config").Path() 触发 MkdirAll）。
func TestGetConfigFilenameFastPathNoSideEffect(t *testing.T) {
	tmp := chdirTmp(t)

	src := filepath.Join(tmp, "exists.toml")
	require.NoError(t, os.WriteFile(src, []byte("app_env = \"test\"\n"), 0o644))

	got, err := config.GetConfigFilename(src)

	assert.NoError(t, err)
	assert.Equal(t, src, got, "显式本地路径应原样返回")
	_, statErr := os.Stat(filepath.Join(tmp, "storage"))
	assert.True(t, os.IsNotExist(statErr), "快速路径不应创建 storage 目录（查询零副作用）")
}

// TestGetConfigFilenameEmptyCopiesExample 空路径走落盘分支：复制 example
// 模板为 config.toml（返回相对 CWD 的既有路径形态，行为不随快速路径改变）。
func TestGetConfigFilenameEmptyCopiesExample(t *testing.T) {
	tmp := chdirTmp(t)

	dir := filepath.Join(tmp, "storage", "config")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	example := filepath.Join(dir, "config.example.toml")
	require.NoError(t, os.WriteFile(example, []byte("# example marker\n"), 0o644))

	got, err := config.GetConfigFilename("")

	assert.NoError(t, err)
	assert.Equal(t, filepath.Join("storage", "config", "config.toml"), got, "空路径应返回相对 CWD 的落盘路径（既有形态）")
	bs, rerr := os.ReadFile(got)
	require.NoError(t, rerr)
	assert.Equal(t, "# example marker\n", string(bs), "空路径应复制 example 模板内容")
}

// TestGetConfigFilenameExplicitMissingNoCopy 显式路径不存在时仍原样返回：
// 不替用户复制 example、不建目录（防「手滑路径名被静默替换成默认配置」的惊讶面）。
func TestGetConfigFilenameExplicitMissingNoCopy(t *testing.T) {
	tmp := chdirTmp(t)

	missing := filepath.Join(tmp, "nope.toml")

	got, err := config.GetConfigFilename(missing)

	assert.NoError(t, err)
	assert.Equal(t, missing, got, "显式缺失路径应原样返回")
	_, statErr := os.Stat(missing)
	assert.True(t, os.IsNotExist(statErr), "不得替用户落盘该路径")
}
