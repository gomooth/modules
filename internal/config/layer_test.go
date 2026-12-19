package config

import (
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDecodeTree_ArrayKind 表数组与静态数组的解码形态：MetaData.Type 对
// [[x]]（array of tables）返回 ArrayHash、对 x=[...]（含空数组）返回
// Array；树里前者是 []map[string]interface{}、后者是 []interface{}——合并
// 语义（追加 vs 整体替换）就建立在这组判型上。
func TestDecodeTree_ArrayKind(t *testing.T) {
	tree, md, err := decodeTree([]byte("[[c]]\nname=\"a\"\n[s]\nl=[{n=1}]\ne=[]"))
	require.NoError(t, err)

	assert.Equal(t, "ArrayHash", md.Type("c"))
	assert.Equal(t, "Array", md.Type("s", "l"))
	assert.Equal(t, "Array", md.Type("s", "e"))

	cs, ok := tree["c"].([]map[string]interface{})
	require.True(t, ok, "表数组应解码为 []map[string]interface{}")
	require.Len(t, cs, 1)
	assert.Equal(t, "a", cs[0]["name"])

	s, ok := tree["s"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, []interface{}{map[string]interface{}{"n": int64(1)}}, s["l"])
	assert.Len(t, s["e"], 0)
}

// TestMergeTree_ScalarOverrideAndNestedMerge 标量覆盖与嵌套表深合并：overlay
// 的键写入新值、base 独有的键保留。
func TestMergeTree_ScalarOverrideAndNestedMerge(t *testing.T) {
	base := map[string]interface{}{
		"a": map[string]interface{}{"x": int64(1), "y": int64(2)},
		"b": "old",
	}
	overlay := map[string]interface{}{
		"a": map[string]interface{}{"y": int64(3), "z": int64(4)},
		"b": "new",
	}

	merged, warnings, err := MergeTree(base, overlay, toml.MetaData{})
	require.NoError(t, err)
	assert.Empty(t, warnings)
	assert.Equal(t, map[string]interface{}{
		"a": map[string]interface{}{"x": int64(1), "y": int64(3), "z": int64(4)},
		"b": "new",
	}, merged)
}

// TestMergeTree_ArrayHashAppends 表数组追加语义：overlay 的 [[c]] 接在 base
// 元素之后（保序）；base 没有该段时整块放入。
func TestMergeTree_ArrayHashAppends(t *testing.T) {
	base, _, err := decodeTree([]byte("[[c]]\nname=\"a\""))
	require.NoError(t, err)
	overlay, overlayMD, err := decodeTree([]byte("[[c]]\nname=\"b\""))
	require.NoError(t, err)

	merged, warnings, err := MergeTree(base, overlay, overlayMD)
	require.NoError(t, err)
	assert.Empty(t, warnings)
	cs, ok := merged["c"].([]interface{})
	require.True(t, ok, "追加结果应为 []interface{}")
	require.Len(t, cs, 2)
	assert.Equal(t, "a", cs[0].(map[string]interface{})["name"])
	assert.Equal(t, "b", cs[1].(map[string]interface{})["name"])

	// base 无该表数组：整块放入（单元素）
	merged2, _, err := MergeTree(map[string]interface{}{"other": int64(1)}, overlay, overlayMD)
	require.NoError(t, err)
	cs2, ok := merged2["c"].([]map[string]interface{})
	require.True(t, ok)
	require.Len(t, cs2, 1)
	assert.Equal(t, "b", cs2[0]["name"])
}

// TestMergeTree_StaticArrayReplaces 静态数组整体替换语义：overlay 的 c=[...]
// 不是表数组，直接覆盖 base 的表数组；空数组同样替换（清空）。
func TestMergeTree_StaticArrayReplaces(t *testing.T) {
	base, _, err := decodeTree([]byte("[[c]]\nname=\"a\"\n[[c]]\nname=\"b\""))
	require.NoError(t, err)
	overlay, overlayMD, err := decodeTree([]byte("c=[{name=\"z\"}]"))
	require.NoError(t, err)

	merged, warnings, err := MergeTree(base, overlay, overlayMD)
	require.NoError(t, err)
	assert.Empty(t, warnings)
	assert.Equal(t, []interface{}{map[string]interface{}{"name": "z"}}, merged["c"])

	overlayEmpty, overlayEmptyMD, err := decodeTree([]byte("c=[]"))
	require.NoError(t, err)
	mergedEmpty, _, err := MergeTree(base, overlayEmpty, overlayEmptyMD)
	require.NoError(t, err)
	assert.Len(t, mergedEmpty["c"], 0)
}

// TestMergeTree_WarnsUnknownTopLevel overlay 引入 base 没有的顶层段按一条
// 告警汇总、键名字母序；modules 段例外（overlay 本就只写模块差异）照常并入
// 不告警。
func TestMergeTree_WarnsUnknownTopLevel(t *testing.T) {
	overlay := map[string]interface{}{
		"foo":     map[string]interface{}{},
		"modules": map[string]interface{}{"x": map[string]interface{}{}},
	}

	merged, warnings, err := MergeTree(map[string]interface{}{}, overlay, toml.MetaData{})
	require.NoError(t, err)
	require.Len(t, warnings, 1)
	assert.Equal(t, "overlay introduces top-level section missing from base", warnings[0].Message)
	assert.Equal(t, []string{"foo"}, warnings[0].Keys)

	mods, ok := merged["modules"].(map[string]interface{})
	require.True(t, ok)
	_, ok = mods["x"]
	assert.True(t, ok)

	// 多个未知段按字母序汇总进同一条告警
	_, warnings, err = MergeTree(map[string]interface{}{},
		map[string]interface{}{"zoo": int64(1), "bar": int64(2)}, toml.MetaData{})
	require.NoError(t, err)
	require.Len(t, warnings, 1)
	assert.Equal(t, []string{"bar", "zoo"}, warnings[0].Keys)
}

// TestMergeTree_DoesNotMutateInputs 合并不改入参：base 与 overlay 在合并后
// 与各自重解码出的独立快照逐值相等。
func TestMergeTree_DoesNotMutateInputs(t *testing.T) {
	baseRaw := []byte("[a]\nx=1\n[[c]]\nname=\"a\"")
	overlayRaw := []byte("[a]\ny=2\n[[c]]\nname=\"b\"")
	base, _, err := decodeTree(baseRaw)
	require.NoError(t, err)
	overlay, overlayMD, err := decodeTree(overlayRaw)
	require.NoError(t, err)
	baseSnapshot, _, err := decodeTree(baseRaw)
	require.NoError(t, err)
	overlaySnapshot, _, err := decodeTree(overlayRaw)
	require.NoError(t, err)

	_, _, err = MergeTree(base, overlay, overlayMD)
	require.NoError(t, err)

	assert.Equal(t, baseSnapshot, base)
	assert.Equal(t, overlaySnapshot, overlay)
}

// TestOverlayPath overlay 文件路径推导：同目录同扩展名，主干名后插环境标识。
func TestOverlayPath(t *testing.T) {
	assert.Equal(t, "/a/config.prod.toml", OverlayPath("/a/config.toml", "prod"))
	assert.Equal(t, "config.prod.toml", OverlayPath("config.toml", "prod"))
}
