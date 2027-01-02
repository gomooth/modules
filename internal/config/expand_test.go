package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestExpandTree_Syntax 引用语法全形态：设值替换、未设值空串、`:-` 缺省
// （未设置与空串都取缺省）、`$${` 转义、小写名不属变量语法原样保留、引用
// 与前后文本拼接。
func TestExpandTree_Syntax(t *testing.T) {
	vars := MapVars(map[string]string{"A": "v", "EMPTY": ""})
	tree := map[string]interface{}{
		"a": "${A}",
		"b": "${B:-dft}",
		"c": "${EMPTY:-dft}",
		"d": "$${A}",
		"e": "${lower}",
		"f": "${A}/x",
	}

	require.NoError(t, ExpandTree(tree, vars))

	assert.Equal(t, map[string]interface{}{
		"a": "v",
		"b": "dft",
		"c": "dft",
		"d": "${A}",
		"e": "${lower}",
		"f": "v/x",
	}, tree)
}

// TestExpandTree_NestedAndSlices 嵌套表与数组（含数组元素里的表）同样展开。
func TestExpandTree_NestedAndSlices(t *testing.T) {
	vars := MapVars(map[string]string{"A": "v"})
	tree := map[string]interface{}{
		"s": map[string]interface{}{
			"t": []interface{}{"${A}", map[string]interface{}{"u": "${A}"}},
		},
	}

	require.NoError(t, ExpandTree(tree, vars))

	assert.Equal(t, map[string]interface{}{
		"s": map[string]interface{}{
			"t": []interface{}{"v", map[string]interface{}{"u": "v"}},
		},
	}, tree)
}

// TestExpandTree_SkipsNonString 变量替换只作用于 string 值：数值、布尔、浮点
// 原样不动。
func TestExpandTree_SkipsNonString(t *testing.T) {
	tree := map[string]interface{}{"i": 1, "b": true, "f": 1.5}

	require.NoError(t, ExpandTree(tree, MapVars(map[string]string{"A": "v"})))

	assert.Equal(t, map[string]interface{}{"i": 1, "b": true, "f": 1.5}, tree)
}

// TestExpandTree_NoRecursiveExpansion 一轮替换不递归：变量值里再出现 `${…}`
// 不二次展开（密钥里碰巧含该形态时不得被解析）。
func TestExpandTree_NoRecursiveExpansion(t *testing.T) {
	vars := MapVars(map[string]string{"A": "${B}", "B": "x"})
	tree := map[string]interface{}{"v": "${A}"}

	require.NoError(t, ExpandTree(tree, vars))

	assert.Equal(t, map[string]interface{}{"v": "${B}"}, tree)
}

// TestExpandTree_RequiredMissing `:?` 必选变量未设置：报错带配置键路径（点号
// 连接）、变量名与消息；无消息形态（`${X:}`）报错不带消息尾巴。
func TestExpandTree_RequiredMissing(t *testing.T) {
	withMsg := map[string]interface{}{
		"server": map[string]interface{}{
			"user": map[string]interface{}{"addr": "${X:?必须给}"},
		},
	}
	err := ExpandTree(withMsg, MapVars(nil))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "server.user.addr")
	assert.Contains(t, err.Error(), "X")
	assert.Contains(t, err.Error(), "必须给")

	noMsg := map[string]interface{}{
		"server": map[string]interface{}{
			"user": map[string]interface{}{"addr": "${X:}"},
		},
	}
	err = ExpandTree(noMsg, MapVars(nil))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "server.user.addr")
	assert.Contains(t, err.Error(), "X")
}

// TestExpandString_BoundariesKeptLiteral 扫描器边界：不成引用的 `$` 形态整段
// 原样保留——未闭合的 `${`、不成对的孤立 `$`、嵌套 `${${A}}`（内层不构成
// 合法变量名）、未知操作符（如 `:+`）。
func TestExpandString_BoundariesKeptLiteral(t *testing.T) {
	vars := MapVars(map[string]string{"A": "v"})
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "未闭合的 ${", in: "a${X", want: "a${X"},
		{name: "孤立 $ 不成对", in: "pa$$word$", want: "pa$$word$"},
		{name: "嵌套引用不展开", in: "${${A}}", want: "${${A}}"},
		{name: "未知操作符原样", in: "${A:+x}", want: "${A:+x}"},
		{name: "边界前后的正常引用照常展开", in: "${A} ${B:+y}", want: "v ${B:+y}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := expandString(tc.in, "k", vars)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// TestResolveFileRef_ReadsTrimmed file: 引用取文件内容并去掉首尾空白。
func TestResolveFileRef_ReadsTrimmed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret")
	require.NoError(t, os.WriteFile(path, []byte("  s3cret\n"), 0o600))

	got, err := resolveFileRef("file:" + path)

	require.NoError(t, err)
	assert.Equal(t, "s3cret", got)
}

// TestResolveFileRef_MissingFile 引用的文件不存在：报错信息含该路径（启动即报，
// 不得静默成空串）。
func TestResolveFileRef_MissingFile(t *testing.T) {
	_, err := resolveFileRef("file:/nonexistent")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "/nonexistent")
}

// TestResolveFileRef_RejectsEmptyFile 引用的文件存在但去空白后为空：报错——
// 引用了却取不到值属部署错误，静默成空串会把密码/密钥变成空值。
func TestResolveFileRef_RejectsEmptyFile(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "empty")
	require.NoError(t, os.WriteFile(empty, []byte("  \n"), 0o600))

	_, err := resolveFileRef("file:" + empty)

	require.Error(t, err)
	assert.Contains(t, err.Error(), empty)
}

// TestExpandTree_FileRefThroughSource 变量值以 file: 开头时展开结果取文件内容
// （secrets 经变量注入的通路）。
func TestExpandTree_FileRefThroughSource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret")
	require.NoError(t, os.WriteFile(path, []byte("from-file\n"), 0o600))

	tree := map[string]interface{}{"secret": "${SECRET}"}

	require.NoError(t, ExpandTree(tree, MapVars(map[string]string{"SECRET": "file:" + path})))

	assert.Equal(t, "from-file", tree["secret"])
}

// TestExpandTree_EnvVarsSource 进程环境作为变量来源的通路。
func TestExpandTree_EnvVarsSource(t *testing.T) {
	t.Setenv("EXPAND_TEST_VAR", "from-env")
	tree := map[string]interface{}{"v": "${EXPAND_TEST_VAR}"}

	require.NoError(t, ExpandTree(tree, EnvVars()))

	assert.Equal(t, "from-env", tree["v"])
}

// TestExpandTree_ArrayOfTablesDecodedByBurntSushi 数组表（[[x]]）经 toml 解码
// 后是 []map[string]interface{}（不是 []interface{}），元素内的引用同样要展开——
// 示例配置的密钥键（[[data.persistent.connects]] 的 dsn）正是这个形态。
func TestExpandTree_ArrayOfTablesDecodedByBurntSushi(t *testing.T) {
	const raw = `
[[data.persistent.connects]]
name = "platform"
dsn = "${DB_DSN:-fallback}"
[[data.persistent.connects]]
name = "audit"
dsn = "${DB_DSN}"
`
	connects := func(t *testing.T, tree map[string]interface{}) []map[string]interface{} {
		t.Helper()
		return tree["data"].(map[string]interface{})["persistent"].(map[string]interface{})["connects"].([]map[string]interface{})
	}

	var unset map[string]interface{}
	_, err := toml.Decode(raw, &unset)
	require.NoError(t, err)
	require.NoError(t, ExpandTree(unset, MapVars(nil)))
	assert.Equal(t, "fallback", connects(t, unset)[0]["dsn"], "DB_DSN 未设置时取缺省值")
	assert.Equal(t, "", connects(t, unset)[1]["dsn"], "无缺省的引用未设置展开为空串")

	var fromEnv map[string]interface{}
	_, err = toml.Decode(raw, &fromEnv)
	require.NoError(t, err)
	require.NoError(t, ExpandTree(fromEnv, MapVars(map[string]string{"DB_DSN": "mysql://x"})))
	assert.Equal(t, "mysql://x", connects(t, fromEnv)[0]["dsn"], "设值后缺省值不生效")
	assert.Equal(t, "mysql://x", connects(t, fromEnv)[1]["dsn"])
}

// TestExpandTree_ShipHeadersMandatoryEvenWhenDisabled 展开与开关无关：加载期
// 展开整棵配置树、不看 enabled——ship 关着时 headers 里的 `${VAR:?}` 必选
// 变量同样必填。故 ship 段密钥须用 `${VAR}` / `${VAR:-}`，勿用 `${VAR:?}`
// （文档与示例配置的 headers 行保持注释态均守此口径）。
func TestExpandTree_ShipHeadersMandatoryEvenWhenDisabled(t *testing.T) {
	newTree := func() (map[string]interface{}, map[string]interface{}) {
		headers := map[string]interface{}{"Authorization": "${SHIP_AUTH:?}", "topic_id": "t"}
		tree := map[string]interface{}{
			"app": map[string]interface{}{
				"log": map[string]interface{}{
					"ship": map[string]interface{}{"enabled": false, "headers": headers},
				},
			},
		}
		return tree, headers
	}

	// 未设置：即便 ship 关着也报错，错误带键路径与变量名
	tree, _ := newTree()
	err := ExpandTree(tree, MapVars(nil))
	require.Error(t, err, "ship 关着必选变量同样报错——展开与 enabled 无关")
	assert.Contains(t, err.Error(), "app.log.ship.headers.Authorization")
	assert.Contains(t, err.Error(), "SHIP_AUTH")

	// 设值后照常展开（原位写回，headers 即树内同一 map）
	tree, headers := newTree()
	require.NoError(t, ExpandTree(tree, MapVars(map[string]string{"SHIP_AUTH": "Basic x"})))
	assert.Equal(t, "Basic x", headers["Authorization"])
	assert.Equal(t, "t", headers["topic_id"], "普通值不受必选变量影响")
}

// TestChainedVars_PrimaryWins 组合来源：primary 命中即用（含空串），未命中
// 才回退 fallback。
func TestChainedVars_PrimaryWins(t *testing.T) {
	vars := ChainedVars(
		MapVars(map[string]string{"A": "from-primary", "EMPTY": ""}),
		MapVars(map[string]string{"A": "from-fallback", "B": "from-fallback", "EMPTY": "from-fallback"}),
	)
	tree := map[string]interface{}{"a": "${A}", "b": "${B}", "e": "${EMPTY}", "d": "${EMPTY:-dft}"}

	require.NoError(t, ExpandTree(tree, vars))

	// 主源命中即用——空串也算命中，遮蔽回退源的同名值；而 ${VAR:-缺省} 把
	// 空串视为未设置、照常取缺省（两处口径不同，各有用例钉住）
	assert.Equal(t, map[string]interface{}{"a": "from-primary", "b": "from-fallback", "e": "", "d": "dft"}, tree)
}
