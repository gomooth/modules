// 模块清单对拍守护（防装配清单漂移事故）：
// modules/ 树（有 Module 出口的模块目录）与 modules.go 装配清单双向对账——
// 目录存在但清单丢失（rsync 覆盖/重整漂移）= 模块装配蒸发、注入位静默回退，
// 恒真断言全绿掩盖事故；清单引用不存在模块 = 手滑错名静默漏装。
// 守护为源文本对拍（同 lang_consistency 手法：不 import modules 包，平台层
// 零模块 import 兼容）。违规检测抽为纯函数 manifestViolations（fixture 自测
// 直调，同 TestConsistencyLogicDetects 先例）。模块出口判定与包名前缀无关
// （\w+\.IModule，对齐 guard_test 的模块根包扫描形态）；清单由 mooth 独占
// 维护，红灯修复入口 = mooth regen-manifest。
package archtest

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"server-api/testhelper"
)

// moduleExportRe 模块出口判定（别名无关：\w+ 命中任意包名前缀）。
var moduleExportRe = regexp.MustCompile(`(?m)^var Module \w+\.IModule`)

// manifestImportRe 装配清单 import 行（引号内捕获模块名；行首制表符锚定
// 排除注释行——注释掉的 import 字串仍在但装配已失效，同属漏装事故形态）。
var manifestImportRe = regexp.MustCompile(`(?m)^\t"server-api/modules/(\w+)"`)

// scanModuleTree 扫 modules/ 一级子目录：module.go 存在且含 Module 出口的目录名集。
func scanModuleTree(t *testing.T, root string) map[string]bool {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, "modules"))
	require.NoError(t, err)
	tree := map[string]bool{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, "modules", e.Name(), "module.go"))
		if os.IsNotExist(err) {
			continue // 无 module.go 的目录非模块（自动豁免）
		}
		require.NoError(t, err)
		if moduleExportRe.Match(data) {
			tree[e.Name()] = true
		}
	}
	return tree
}

// scanManifest 读 modules.go，收集装配清单 import 的模块名集。
func scanManifest(t *testing.T, root string) map[string]bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "modules", "modules.go"))
	require.NoError(t, err)
	manifest := map[string]bool{}
	for _, m := range manifestImportRe.FindAllStringSubmatch(string(data), -1) {
		manifest[m[1]] = true
	}
	require.NotEmpty(t, manifest, "装配清单未引用任何模块——modules.go 形态漂移")
	return manifest
}

// manifestViolations 返回模块树与装配清单的偏差描述列表（纯函数，fixture
// 自测直调）：树有清单无 = 装配蒸发；清单有树无 = 幽灵引用。差异 sort 确定序。
func manifestViolations(tree, manifest map[string]bool) []string {
	missing := []string{}
	for m := range tree {
		if !manifest[m] {
			missing = append(missing, m)
		}
	}
	sort.Strings(missing)
	ghost := []string{}
	for m := range manifest {
		if !tree[m] {
			ghost = append(ghost, m)
		}
	}
	sort.Strings(ghost)

	var vs []string
	for _, m := range missing {
		vs = append(vs, "模块 "+m+" 有 Module 出口但装配清单缺失（模块装配蒸发：清单漂移致注入位静默回退）——清单由 mooth 独占维护，修复入口：mooth regen-manifest")
	}
	for _, m := range ghost {
		vs = append(vs, "装配清单引用模块 "+m+" 无 Module 出口目录（手滑错名/目录丢失，静默漏装）——清单由 mooth 独占维护，修复入口：mooth regen-manifest")
	}
	return vs
}

func TestModuleManifestMatchesTree(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)

	for _, v := range manifestViolations(scanModuleTree(t, root), scanManifest(t, root)) {
		t.Error(v)
	}
}

// TestModuleManifestLogicDetects fixture 自测：tempdir 合成树直调扫描器，
// 钉死「别名前缀模块出口仍命中」（出口判定别名无关）与双向偏差检出。
func TestModuleManifestLogicDetects(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		path := filepath.Join(root, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	write("modules/standard/module.go", "package standard\n\nvar Module fwmod.IModule = &module{}\n")
	write("modules/aliased/module.go", "package aliased\n\nvar Module mfw.IModule = &module{}\n")
	write("modules/modules.go", "package modules\n\nimport (\n\t\"server-api/modules/standard\"\n\t\"server-api/modules/ghost\"\n)\n")

	tree := scanModuleTree(t, root)
	manifest := scanManifest(t, root)

	require.True(t, tree["standard"], "标准形态模块未被识别为模块出口")
	require.True(t, tree["aliased"], "别名前缀模块出口未被识别——出口判定必须别名无关")

	vs := manifestViolations(tree, manifest)
	joined := strings.Join(vs, "\n")
	require.Contains(t, joined, "aliased", "缺清单模块未被检出（装配蒸发方向）")
	require.Contains(t, joined, "ghost", "幽灵引用未被检出（手滑错名方向）")
}

// TestModuleManifestUsesModuleLevelRelease 装配清单生成形态守护：模块
// 释放须经 RegisterModuleRelease（模块级先于设施级执行）。旧版 mooth 跑
// regen-manifest 会生成 RegisterRelease 行（编译兼容但静默回退到倒挂形
// 态）——红灯即提示升级 mooth ≥ 配套版本。
func TestModuleManifestUsesModuleLevelRelease(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)
	data, err := os.ReadFile(filepath.Join(root, "modules", "modules.go"))
	require.NoError(t, err)
	require.Contains(t, string(data), "RegisterModuleRelease",
		"modules.go 应使用 RegisterModuleRelease（旧 mooth regen 回退=倒挂形态，升级 mooth）")
}
