package modules

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/testhelper"
)

// TestModuleConfigSectionNamesMatchTree 段名清单 ↔ 模块树对拍：私有配置段名
// 由装配清单实例的包路径派生，须与 modules/ 下声明模块出口的目录名集合
// 一致——段名漂移即配置段核对失准（合法段名被告警、拼错的段名漏报）。
func TestModuleConfigSectionNamesMatchTree(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)

	entries, err := os.ReadDir(filepath.Join(root, "modules"))
	require.NoError(t, err)

	var want []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, "modules", e.Name(), "module.go"))
		if os.IsNotExist(err) {
			continue
		}
		require.NoError(t, err)
		if strings.Contains(string(data), "var Module ") {
			want = append(want, e.Name())
		}
	}
	sort.Strings(want)
	require.NotEmpty(t, want, "模块树扫描为空：段名守护失去判定面")

	assert.Equal(t, want, ConfigSectionNames())
}
