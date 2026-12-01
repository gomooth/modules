// 词条对拍守护：有 langs/ 子目录的模块，internal/ecode 码表
// 与 langs 词条双向对拍——码必有词条（漏登记 = 运行时静默降级成内建文案，
// X-Language 切换无效且无报警）、词条必有码（孤儿词条 = 死数据）。无 langs
// 目录的模块自动豁免——目录存在性即模块意图表达（词条化与否由模块自决）。
package archtest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/testhelper"
)

// ecodeNewRe ecode 定义行（xerror 构造，首参即码；非字面量不匹配——守护只
// 保证字面量码的对拍完整性，与 mooth genapi ecode_link 同口径）。
var ecodeNewRe = regexp.MustCompile(`(?:NewWithMessage|NewWithHTTPStatus)\(\s*(\d+)`)

// scanEcodeFiles 扫码源文件集的字面量码表（码 → 内建文案行）。模块版与
// shared 版共用（模块传 internal/ecode/*.go，shared 传 shared/lang/*.go）。
// _test.go 非码表权威（fixture 字面量码构造不入对拍），跳过。
// 同码重复出现（文件集合内 ≥2 处）即报错——静默去重会让词条守护漏判
// 重复码共存（两 var 同词条键，覆盖式无报警）。
func scanEcodeFiles(t *testing.T, files []string) map[int]bool {
	t.Helper()
	codes, dups, err := scanCodeCounts(files)
	if err != nil {
		t.Fatalf("%v", err)
	}
	for _, d := range dups {
		t.Errorf("码表重复: %s", d)
	}
	return codes
}

// scanCodeCounts 扫描文件集的字面量码（纯函数，守护用例直调断言）：
// 返回码集、重复出现描述（「码 N 出现 M 处: a.go / b.go」）、读文件
// 错误。跨模块同码合法（段隔离），传入文件集合即重复检测边界。
func scanCodeCounts(files []string) (map[int]bool, []string, error) {
	codes := map[int]bool{}
	codeFiles := map[int][]string{}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, nil, fmt.Errorf("读取 %s 失败: %w", file, err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "//") {
				continue
			}
			if m := ecodeNewRe.FindStringSubmatch(line); m != nil {
				code, err := strconv.Atoi(m[1])
				if err != nil {
					continue
				}
				codes[code] = true
				codeFiles[code] = append(codeFiles[code], filepath.Base(file))
			}
		}
	}
	var dups []string
	for code, fs := range codeFiles {
		if len(fs) >= 2 {
			dups = append(dups, fmt.Sprintf("码 %d 出现 %d 处: %s", code, len(fs), strings.Join(fs, " / ")))
		}
	}
	return codes, dups, nil
}

// scanModuleEcodes 扫模块 internal/ecode/*.go 的字面量码表（码 → 内建文案行）。
// internal/ecode 目录不存在返回空表（模块无 ecode 定义，词条→码方向的孤儿
// 判定仍适用）。
func scanModuleEcodes(t *testing.T, modDir string) map[int]bool {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(modDir, "internal", "ecode", "*.go"))
	if err != nil {
		t.Fatalf("glob %s 失败: %v", modDir, err)
	}
	return scanEcodeFiles(t, files)
}

// scanModuleLangs 扫模块 langs/*.json 词条（语言 → 码集合）。
func scanModuleLangs(t *testing.T, modDir string) map[string]map[int]bool {
	t.Helper()
	entries := map[string]map[int]bool{}
	files, err := filepath.Glob(filepath.Join(modDir, "langs", "*.json"))
	if err != nil {
		t.Fatalf("glob %s 失败: %v", modDir, err)
	}
	for _, file := range files {
		lang := strings.TrimSuffix(filepath.Base(file), ".json")
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("读取 %s 失败: %v", file, err)
		}
		parsed := map[string]string{}
		if err := json.Unmarshal(data, &parsed); err != nil {
			t.Fatalf("解析 %s 失败（非合法 json 对象）: %v", file, err)
		}
		set := map[int]bool{}
		for key := range parsed {
			code, err := strconv.Atoi(key)
			if err != nil {
				t.Fatalf("%s 词条键 %q 非数字码（langs 键必须是 ecode 码数字串）: %v", file, key, err)
			}
			set[code] = true
		}
		entries[lang] = set
	}
	return entries
}

// consistencyErrors 双向对拍：码 → 每语言必有词条；词条码 → 必有 ecode 定义；
// langs 目录存在但零 json 词条文件（调用方已过滤无 langs 目录的模块）且码表
// 非空 → 全数静默降级，报错指路。
func consistencyErrors(module string, codes map[int]bool, langs map[string]map[int]bool) []string {
	var errs []string

	// 空 langs 目录（码表非空却无任何语言文件——误删 json/坏合并的典型形态）
	if len(langs) == 0 && len(codes) > 0 {
		errs = append(errs, module+": langs 目录无 json 词条文件（"+strconv.Itoa(len(codes))+" 个码全部静默降级——补建 langs/<语言>.json 并登记词条）")
		return errs
	}

	// 码 → 词条（漏登记 = 静默降级源头）
	for code := range codes {
		for lang, set := range langs {
			if !set[code] {
				errs = append(errs, module+": 码 "+strconv.Itoa(code)+" 缺 "+lang+" 词条（在 langs/"+lang+".json 补登记）")
			}
		}
	}
	// 词条 → 码（孤儿词条 = 死数据）
	for lang, set := range langs {
		for code := range set {
			if !codes[code] {
				errs = append(errs, module+": "+lang+" 词条 "+strconv.Itoa(code)+" 无 ecode 定义（孤儿词条）")
			}
		}
	}
	sort.Strings(errs)
	return errs
}

// TestLangEcodeConsistency 全仓模块词条对拍（有 langs/ 目录的模块才启用）。
func TestLangEcodeConsistency(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	if err != nil {
		t.Fatalf("find project root failed: %v", err)
	}
	modsDir := filepath.Join(root, "modules")
	entries, err := os.ReadDir(modsDir)
	if err != nil {
		t.Fatalf("read modules dir failed: %v", err)
	}

	checked := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		modDir := filepath.Join(modsDir, e.Name())
		if _, err := os.Stat(filepath.Join(modDir, "langs")); err != nil {
			continue // 无 langs 目录 = 不走 lang 管线（account 先例），豁免
		}
		checked++
		errs := consistencyErrors(e.Name(), scanModuleEcodes(t, modDir), scanModuleLangs(t, modDir))
		if len(errs) > 0 {
			t.Errorf("模块 %s 码表与词条不一致:\n  %s", e.Name(), strings.Join(errs, "\n  "))
		}
	}
	if checked == 0 {
		t.Fatal("未扫到任何含 langs/ 的模块——守护失效（fixture 级问题，检查扫描逻辑）")
	}
}

// TestSharedLangEcodeConsistency 通用词条对拍：shared 码表（shared/lang
// msg.go 100xxx 消息码 + shared/ecode 3xxx/4xxx 语义码）↔ shared/lang/langs
// 词条双向 + 旧路径退役断言（回写 storage/langs 不进加载管线，词条会
// 静默丢——复活即红）。语义码码源含 shared/ecode——补一半漏一半不再
// 静默（3xxx/4xxx 词条化缺口曾对守护不可见）。
func TestSharedLangEcodeConsistency(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	if err != nil {
		t.Fatalf("find project root failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "storage", "langs")); err == nil {
		t.Fatal("storage/langs 仍存在（词条已迁 shared/lang/langs，旧路径不进加载管线）")
	}
	files, err := filepath.Glob(filepath.Join(root, "shared", "lang", "*.go"))
	if err != nil {
		t.Fatalf("glob shared/lang 失败: %v", err)
	}
	// 单层 glob（平铺假设）：编码规则钉死 shared/ecode 平铺单文件形态，子包出现即漏扫
	ecodeFiles, err := filepath.Glob(filepath.Join(root, "shared", "ecode", "*.go"))
	if err != nil {
		t.Fatalf("glob shared/ecode 失败: %v", err)
	}
	files = append(files, ecodeFiles...)
	codes := scanEcodeFiles(t, files)
	if len(codes) == 0 {
		t.Fatal("未扫到 shared 码表——守护失效（fixture 级问题，检查扫描逻辑）")
	}
	if _, ok := codes[3001]; !ok {
		t.Fatal("未扫到 shared/ecode 语义码——扩源失效（码源不含 3xxx/4xxx）")
	}
	langs := scanModuleLangs(t, filepath.Join(root, "shared", "lang"))
	errs := consistencyErrors("shared/lang+ecode", codes, langs)
	if len(errs) > 0 {
		t.Errorf("shared 码表与词条不一致:\n  %s", strings.Join(errs, "\n  "))
	}
}

// TestConsistencyLogicDetects 守护逻辑自测（Review Focus #5）：漏词条与孤儿
// 词条两个方向都必须能红。TempDir 三 fixture：健康 / 码无词条 / 词条无码。
func TestConsistencyLogicDetects(t *testing.T) {
	writeFixture := func(t *testing.T, ecodeSrc string, langJSON string) (map[int]bool, map[string]map[int]bool) {
		t.Helper()
		dir := t.TempDir()
		if ecodeSrc != "" {
			if err := os.MkdirAll(filepath.Join(dir, "internal", "ecode"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "internal", "ecode", "ecode.go"), []byte(ecodeSrc), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if langJSON != "" {
			if err := os.MkdirAll(filepath.Join(dir, "langs"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "langs", "zh-CN.json"), []byte(langJSON), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return scanModuleEcodes(t, dir), scanModuleLangs(t, dir)
	}

	const ecodeBoth = `package ecode

import "github.com/gomooth/xerror/xcode"

var A = xcode.NewWithMessage(600001, "甲")
var B = xcode.NewWithMessage(600002, "乙")
`
	const ecodeOne = `package ecode

import "github.com/gomooth/xerror/xcode"

var A = xcode.NewWithMessage(600001, "甲")
`

	t.Run("健康模块零错误", func(t *testing.T) {
		codes, langs := writeFixture(t, ecodeBoth, `{"600001": "甲", "600002": "乙"}`)
		assert.Empty(t, consistencyErrors("demo", codes, langs))
	})

	t.Run("码缺词条报错", func(t *testing.T) {
		codes, langs := writeFixture(t, ecodeBoth, `{"600001": "甲"}`)
		errs := consistencyErrors("demo", codes, langs)
		require.Len(t, errs, 1)
		assert.Contains(t, errs[0], "600002")
		assert.Contains(t, errs[0], "zh-CN")
	})

	t.Run("孤儿词条报错", func(t *testing.T) {
		codes, langs := writeFixture(t, ecodeOne, `{"600001": "甲", "600009": "孤儿"}`)
		errs := consistencyErrors("demo", codes, langs)
		require.Len(t, errs, 1)
		assert.Contains(t, errs[0], "600009")
		assert.Contains(t, errs[0], "孤儿词条")
	})

	t.Run("空 langs 目录报错", func(t *testing.T) {
		// langs/ 目录存在但零 json 文件：码表非空却全数静默降级（删光 json
		// 保留目录是守护能看见却放过的形态）
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "internal", "ecode"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "internal", "ecode", "ecode.go"), []byte(ecodeOne), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "langs"), 0o755); err != nil {
			t.Fatal(err)
		}
		errs := consistencyErrors("demo", scanModuleEcodes(t, dir), scanModuleLangs(t, dir))
		require.Len(t, errs, 1)
		assert.Contains(t, errs[0], "langs")
		assert.Contains(t, errs[0], "静默降级")
	})

	t.Run("测试文件不入码表", func(t *testing.T) {
		// ecode 包的 _test.go（fixture 字面量码构造）不是码表权威——
		// 扫进对拍会以孤儿词条误红
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "internal", "ecode"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "internal", "ecode", "ecode.go"), []byte(ecodeOne), 0o644); err != nil {
			t.Fatal(err)
		}
		testSrc := `package ecode

import "github.com/gomooth/xerror/xcode"

var Fixture = xcode.NewWithMessage(600099, "fixture 码不应入表")
`
		if err := os.WriteFile(filepath.Join(dir, "internal", "ecode", "ecode_test.go"), []byte(testSrc), 0o644); err != nil {
			t.Fatal(err)
		}

		files, err := filepath.Glob(filepath.Join(dir, "internal", "ecode", "*.go"))
		require.NoError(t, err)
		require.Len(t, files, 2, "fixture 应含 ecode.go 与 ecode_test.go 两个文件")

		codes := scanEcodeFiles(t, files)
		assert.Contains(t, codes, 600001, "非测试文件的码正常入表")
		assert.NotContains(t, codes, 600099, "_test.go 的字面量码不入码表")
	})
}

// TestScanCodeCountsDetectsDuplicate 重复码检测（守护增强）：同一调用方
// 文件集合内同码 ≥2 处（同文件两 var 或 ecode.go/vars.go 跨文件）必须
// 可见——静默去重会让词条守护漏判（重复码两 var 同词条键，覆盖式共存
// 无报警）。跨模块同码为合法（各模块段隔离），传入集合即检测边界。
func TestScanCodeCountsDetectsDuplicate(t *testing.T) {
	dir := t.TempDir()
	f1 := filepath.Join(dir, "vars.go")
	f2 := filepath.Join(dir, "ecode.go")
	require.NoError(t, os.WriteFile(f1, []byte("var A = xcode.NewWithMessage(11001, \"a\")\n"), 0o644))
	require.NoError(t, os.WriteFile(f2, []byte("var B = xcode.NewWithHTTPStatus(11001, 400, \"b\")\n"), 0o644))

	codes, dups, err := scanCodeCounts([]string{f1, f2})
	require.NoError(t, err)
	assert.True(t, codes[11001], "码集应含 11001")
	assert.NotEmpty(t, dups, "同码两处出现应报重复")

	// 单处出现不报：唯一码形态（跨模块隔离语义由调用方集合边界承担）
	codes2, dups2, err2 := scanCodeCounts([]string{f1})
	require.NoError(t, err2)
	assert.True(t, codes2[11001])
	assert.Empty(t, dups2, "单处出现不应报重复")
}

// TestLangsKeyOrder 词条文件键序守护：全部 langs/*.json（shared 与各模块）
// 的错误 KEY 按 code 数值升序（约定见 coding-standard「语言包与国际化」——
// 字符串字典序会让 100xxx 排到 3xxx 前，数值倒挂）。json.Decoder 流式
// 按输入序出键，天然保序检测。
func TestLangsKeyOrder(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	if err != nil {
		t.Fatalf("find project root failed: %v", err)
	}
	dirs, err := filepath.Glob(filepath.Join(root, "shared", "lang", "langs"))
	if err != nil {
		t.Fatalf("glob shared/lang/langs 失败: %v", err)
	}
	dirs = append(dirs,
		mustGlob(t, filepath.Join(root, "modules", "*", "langs"))...)

	checked := 0
	for _, dir := range dirs {
		files, err := filepath.Glob(filepath.Join(dir, "*.json"))
		if err != nil {
			t.Fatalf("glob %s 失败: %v", dir, err)
		}
		for _, f := range files {
			checked++
			assertLangsKeyOrder(t, f)
		}
	}
	if checked == 0 {
		t.Fatal("未扫到任何 langs json——键序守护失效（fixture 级问题）")
	}
}

// assertLangsKeyOrder 断言单个词条文件键为 code 数值升序。
func assertLangsKeyOrder(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", path, err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		t.Errorf("%s 应为 JSON 对象: %v", path, err)
		return
	}
	prev := math.MinInt
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			t.Errorf("%s 解码键失败: %v", path, err)
			return
		}
		key, ok := kt.(string)
		if !ok {
			continue
		}
		code, err := strconv.Atoi(key)
		if err != nil {
			t.Errorf("%s 键 %q 非数字码", path, key)
			continue
		}
		if code <= prev {
			t.Errorf("%s 键序非 code 升序：%d 出现在 %d 之后（约定见 coding-standard）", path, code, prev)
		}
		prev = code
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			t.Errorf("%s 解码值失败（键 %q）: %v", path, key, err)
			return
		}
	}
}

// mustGlob glob 失败即 Fatal 的便捷封装。
func mustGlob(t *testing.T, pattern string) []string {
	t.Helper()
	matches, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatalf("glob %s 失败: %v", pattern, err)
	}
	return matches
}

// TestModuleLangsCoverSharedLanguages 模块语言集覆盖守护：有 langs/ 的模块，
// 其语言文件集必须 ⊇ shared/lang/langs 的语言集（全仓支持语言）。整语言
// 文件缺失对码-词条对拍不可见（对拍按「模块内存在的语言」展开）——缺失
// 语言静默降级成内建文案且守护零报警（mooth 骨架只渲染双语言的系统性洞，
// 市场仓 rbac 首例）。模块内建文案（xerror 中文）非翻译词条，不构成豁免：
// 目录存在即意图=词条化，语言集须齐。
func TestModuleLangsCoverSharedLanguages(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	if err != nil {
		t.Fatalf("find project root failed: %v", err)
	}

	sharedLangs, err := filepath.Glob(filepath.Join(root, "shared", "lang", "langs", "*.json"))
	if err != nil || len(sharedLangs) == 0 {
		t.Fatalf("shared/lang/langs 语言文件缺失（守护锚失效）: %v", err)
	}
	want := make(map[string]bool)
	for _, f := range sharedLangs {
		want[strings.TrimSuffix(filepath.Base(f), ".json")] = true
	}

	modsDir := filepath.Join(root, "modules")
	entries, err := os.ReadDir(modsDir)
	if err != nil {
		t.Fatalf("read modules dir failed: %v", err)
	}

	checked := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		modLangs, _ := filepath.Glob(filepath.Join(modsDir, e.Name(), "langs", "*.json"))
		if len(modLangs) == 0 {
			continue // 无 langs 目录 = 不走 lang 管线，豁免（与码-词条对拍同口径）
		}
		checked++
		got := make(map[string]bool)
		for _, f := range modLangs {
			got[strings.TrimSuffix(filepath.Base(f), ".json")] = true
		}
		for lang := range want {
			if !got[lang] {
				t.Errorf("模块 %s 缺 %s 语言词条文件（langs/%s.json——该语言码全部静默降级，补建并登记词条）", e.Name(), lang, lang)
			}
		}
	}
	if checked == 0 {
		t.Fatal("未扫到任何含 langs/ 的模块——守护失效（fixture 级问题，检查扫描逻辑）")
	}
}
