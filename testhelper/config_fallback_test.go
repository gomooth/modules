package testhelper_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/testhelper"
)

// TestSetupFallsBackToExampleAnchor 验证 fresh clone 场景（无 config.toml）：
// 查找链落空时直接锚定 example 模板路径加载（ParseConfig 快速路径原样
// 返回，不复制不落盘），而非静默跳过（终审 Important #6：此前整包 DB
// 用例静默 skip 造成误导性绿灯）。
func TestSetupFallsBackToExampleAnchor(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)

	confPath := filepath.Join(root, "storage", "config", "config.toml")
	backup := confPath + ".fallback-test.bak"

	// 模拟 fresh clone：移走本地 config.toml
	renameAway := func() {
		if _, err := os.Stat(confPath); err == nil {
			require.NoError(t, os.Rename(confPath, backup))
		}
	}
	restore := func() {
		if _, err := os.Stat(backup); err == nil {
			_ = os.Rename(backup, confPath) // Rename 覆盖语义，无需先删残留
		}
	}
	renameAway()
	t.Cleanup(restore)

	opts := testhelper.DefaultSetupOptions()
	opts.ConfigPath = ""
	err = testhelper.SetupTestWithOptions(opts)
	require.NoError(t, err, "查找落空应回退锚定 example 而非报错")

	assert.NotEmpty(t, global.Config().App.ID, "配置应已从 example 锚定加载")
}
