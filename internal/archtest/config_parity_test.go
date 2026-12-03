// 配置结构守护：CI 测试配置与样例配置的键集合对拍（CI ⊆ 样例）——漂移在此先红。
package archtest

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/testhelper"
)

// tomlKeyPaths 用 toml.Decode 到 map[string]any 后递归收集键路径（数组元素展开为同一路径）。
func tomlKeyPaths(t *testing.T, filename string) map[string]struct{} {
	t.Helper()

	raw, err := os.ReadFile(filename)
	require.NoError(t, err)
	var tree map[string]any
	_, err = toml.Decode(string(raw), &tree)
	require.NoError(t, err)

	paths := make(map[string]struct{})
	var walk func(prefix string, tbl map[string]any)
	walk = func(prefix string, tbl map[string]any) {
		for k, v := range tbl {
			p := k
			if prefix != "" {
				p = prefix + "." + k
			}
			paths[p] = struct{}{}
			switch vv := v.(type) {
			case map[string]any:
				walk(p, vv)
			case []map[string]any: // 表数组（[[x]]）：元素内的键并入同一路径集合
				for _, elem := range vv {
					walk(p, elem)
				}
			}
		}
	}
	walk("", tree)
	return paths
}

// TestCIConfigKeysSubsetOfExample CI 配置以样例为底、只改取值：CI 出现样例
// 里没有的键（段整体漏同步、退役段残留）即红——退役段此前在 CI 配置里
// 存续多个版本无人发现。
func TestCIConfigKeysSubsetOfExample(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)
	ci := tomlKeyPaths(t, filepath.Join(root, "storage/config/config.ci.toml"))
	ex := tomlKeyPaths(t, filepath.Join(root, "storage/config/config.example.toml"))
	// CI 配置键集合为空时下面的子集判定恒真（循环体不执行）；样例键集合
	// 为空则每个 CI 键都判为多出——两者非空才是有效判定
	require.NotEmpty(t, ci, "CI 配置键集合为空：读取或解析面塌缩，子集判定失效")
	require.NotEmpty(t, ex, "样例配置键集合为空：读取或解析面塌缩，子集判定失效")

	var extra []string
	for k := range ci {
		if _, ok := ex[k]; !ok {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	assert.Empty(t, extra, "CI 配置出现样例里没有的键: %v", extra)
}

// TestCIConfigParsesAndValidates CI 配置经正式解析器解析无错——CI 把它复制
// 为 config.toml 跑全量，解析或校验失败即整条流水线哑火。
func TestCIConfigParsesAndValidates(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)

	raw, err := os.ReadFile(filepath.Join(root, "storage/config/config.ci.toml"))
	require.NoError(t, err)

	_, _, err = config.ParseConfig(raw)
	require.NoError(t, err)
}
