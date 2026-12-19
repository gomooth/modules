package config

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

// decodeTree 把 TOML 内容解析为原始树并携带 MetaData：合并期需要
// Type(path...) 判别表数组（[[x]]，返回 ArrayHash）与静态数组（x=[...]，
// 返回 Array）——两者合并语义不同（追加 vs 整体替换）。树里的数组形态：
// 表数组为 []map[string]interface{}，静态数组（含空数组）为 []interface{}。
func decodeTree(content []byte) (map[string]interface{}, toml.MetaData, error) {
	var tree map[string]interface{}
	md, err := toml.Decode(string(content), &tree)
	if err != nil {
		return nil, toml.MetaData{}, err
	}
	return tree, md, nil
}

// MergeTree 把 overlay（同环境只写差异的覆盖层）合并进 base，返回合并结果；
// 不改 base/overlay 入参——结果建立在 base 的深拷贝上，overlay 值写入前
// 一律深拷贝。逐键规则（路径供 overlayMD.Type 判型）：
//  1. 两侧皆嵌套表 → 深合并（递归）
//  2. overlay 键为表数组且 base 同键为数组 → 追加：base 元素转 []interface{}
//     后接上 overlay 元素（overlay 用 [[x]] 增补 base 的表数组，不动既有项）
//  3. 其余（overlay 新增键、标量、静态数组）→ overlay 值深拷贝后覆盖
//
// 告警：overlay 引入 base 没有的顶层段汇总为一条 Warning、键名字母序；
// modules 例外不告警——overlay 本就只写模块差异，模块段可以只在 overlay
// 出现。
func MergeTree(base, overlay map[string]interface{}, overlayMD toml.MetaData) (map[string]interface{}, []Warning, error) {
	merged := deepCopyTable(base)

	mergeTable(merged, overlay, nil, overlayMD)

	var unknown []string
	for k := range overlay {
		if _, ok := base[k]; !ok && k != "modules" {
			unknown = append(unknown, k)
		}
	}
	var warnings []Warning
	if len(unknown) > 0 {
		sort.Strings(unknown)
		warnings = append(warnings, Warning{Message: "overlay introduces top-level section missing from base", Keys: unknown})
	}
	return merged, warnings, nil
}

// mergeTable 把 overlay 逐键并入 dst（dst 必为合并结果私有的深拷贝，可直接
// 就地写）；path 是当前键路径，供 overlayMD.Type 判型。
func mergeTable(dst, overlay map[string]interface{}, path []string, overlayMD toml.MetaData) {
	for k, ov := range overlay {
		child := make([]string, len(path), len(path)+1)
		copy(child, path)
		child = append(child, k)

		if om, ok := ov.(map[string]interface{}); ok {
			if bm, ok := dst[k].(map[string]interface{}); ok {
				mergeTable(bm, om, child, overlayMD)
				continue
			}
		}
		if overlayMD.Type(child...) == "ArrayHash" && isSliceValue(dst[k]) {
			dst[k] = appendTableArray(dst[k], ov)
			continue
		}
		dst[k] = deepCopyValue(ov)
	}
}

// appendTableArray 表数组追加：base 元素转 []interface{} 后接上 overlay 元素
// （两参皆 toml.Decode 树的数组形态：表数组为 []map[string]interface{}，
// 静态数组为 []interface{}）。base 侧元素已是合并结果私有拷贝，overlay 侧
// 元素深拷贝后再挂入。
func appendTableArray(baseSlice, overlaySlice interface{}) []interface{} {
	out := make([]interface{}, 0, 8)
	switch t := baseSlice.(type) {
	case []map[string]interface{}:
		for _, e := range t {
			out = append(out, e)
		}
	case []interface{}:
		out = append(out, t...)
	}
	switch t := overlaySlice.(type) {
	case []map[string]interface{}:
		for _, e := range t {
			out = append(out, deepCopyTable(e))
		}
	case []interface{}:
		for _, e := range t {
			out = append(out, deepCopyValue(e))
		}
	}
	return out
}

// isSliceValue 判定值是否为数组形态（树里的数组只可能是这两种：表数组
// []map[string]interface{} 与静态数组 []interface{}）。
func isSliceValue(v interface{}) bool {
	switch v.(type) {
	case []map[string]interface{}, []interface{}:
		return true
	}
	return false
}

// deepCopyTable 表的深拷贝（合并结果的底座：合并只写拷贝，不改入参）。
func deepCopyTable(src map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(src))
	for k, v := range src {
		out[k] = deepCopyValue(v)
	}
	return out
}

// deepCopyValue 值的深拷贝：map/slice 递归复制，标量原样返回。手写不走
// 反射——树里只会出现 toml.Decode 产出的这几种形态。
func deepCopyValue(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		return deepCopyTable(t)
	case []map[string]interface{}:
		out := make([]map[string]interface{}, len(t))
		for i, e := range t {
			out[i] = deepCopyTable(e)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(t))
		for i, e := range t {
			out[i] = deepCopyValue(e)
		}
		return out
	default:
		return v
	}
}

// OverlayPath 由主配置文件路径推 overlay 文件路径：同目录同扩展名，主干名
// 后插环境标识（config.toml + prod → config.prod.toml）。
func OverlayPath(mainFile, kind string) string {
	ext := filepath.Ext(mainFile)
	return strings.TrimSuffix(mainFile, ext) + "." + kind + ext
}
