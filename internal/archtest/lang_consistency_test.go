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

	xc "github.com/gomooth/xerror/xcode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	// 家族域码源装载（blank import 触发 init xc.Register——家族段词条的
	// 运行时存在性对拍依赖）：102xx jwt / 103xx mq / 104xx framework cache /
	// 105xx pkg storage / 106xx pkg middleware 幂等
	_ "github.com/gomooth/framework/cache"
	_ "github.com/gomooth/mq"
	_ "github.com/gomooth/pkg/http/jwt"
	_ "github.com/gomooth/pkg/http/middleware"
	_ "github.com/gomooth/pkg/storage"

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
	if _, ok := codes[10001]; !ok {
		t.Fatal("未扫到 shared/ecode 语义码——扩源失效（码源不含 100xx/101xx）")
	}
	// shared 语义码恒属族平台 10 段（10000-10999）：<10000 已归还中立
	// 库、≥11000 属模块段——越界即段域漂移。
	for code := range codes {
		if code < 10000 || code >= 11000 {
			t.Errorf("shared/ecode 码 %d 越族平台 10 段（10000-10999）", code)
		}
	}
	langs := scanModuleLangs(t, filepath.Join(root, "shared", "lang"))
	// 家族域段豁免（孤儿方向）：102xx-106xx 等段码定义在家族仓（pkg/
	// framework/mq，经 xc.Register 登记），模板本地扫描不可见——
	// shared/lang/langs 中该段词条只豁免「词条无本地码源」方向（先例：
	// pkg http/jwt 102xx 零词条、pkg middleware 幂等 106xx 有词条——两种
	// 形态同盲区）；100xx/101xx（shared 自有）仍全量双向对拍。新家族段
	// 入表同步扩展。
	// 豁免方向的真防线：familySegmentGuardErrors（运行时码表存在性 +
	// 跨语言键集一致）。
	if famErrs := familySegmentGuardErrors(langs); len(famErrs) > 0 {
		t.Errorf("家族段词条对拍失败:\n  %s", strings.Join(famErrs, "\n  "))
	}
	langs = filterFamilySegmentKeys(langs)
	errs := consistencyErrors("shared/lang+ecode", codes, langs)
	if len(errs) > 0 {
		t.Errorf("shared 码表与词条不一致:\n  %s", strings.Join(errs, "\n  "))
	}
}

// familyCodeSegments 家族域码段表（段=码/100）：码源在家族仓，模板侧
// 只登记词条不定义码。
var familyCodeSegments = map[int]string{
	102: "gomooth/pkg http/jwt",
	103: "gomooth/mq",
	104: "gomooth/framework cache",
	105: "gomooth/pkg storage",
	106: "gomooth/pkg http/middleware 幂等",
}

// filterFamilySegmentKeys 过滤家族域段词条键（孤儿方向豁免，见调用处注释）。
func filterFamilySegmentKeys(langs map[string]map[int]bool) map[string]map[int]bool {
	filtered := make(map[string]map[int]bool, len(langs))
	for lang, set := range langs {
		f := make(map[int]bool, len(set))
		for code := range set {
			if _, ok := familyCodeSegments[code/100]; ok {
				continue
			}
			f[code] = true
		}
		filtered[lang] = f
	}
	return filtered
}

// TestConsistencyLogicDetects 守护逻辑自测：漏词条与孤儿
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
// 的错误 KEY 按 code 数值升序（约定见 ecode-lang-standard「语言包与国际化」——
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
			t.Errorf("%s 键序非 code 升序：%d 出现在 %d 之后（约定见 ecode-lang-standard）", path, code, prev)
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

// TestModuleLangsCoverSharedLanguages 模块强制语言集守护：有 langs/ 的模块，
// 其语言文件集必须 ⊇ 强制语言集 {zh-CN, en-US}（zh-HK 非强制、默认不提供
// ——模块可自带扩展，超出最低要求合法）。整语言文件缺失对码-词条对拍
// 不可见（对拍按「模块内存在的语言」展开）——缺失语言静默降级成内建文案
// 且守护零报警。模块内建文案（xerror 中文）非翻译词条，不构成豁免：
// 目录存在即意图=词条化，语言集须齐。
func TestModuleLangsCoverSharedLanguages(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	if err != nil {
		t.Fatalf("find project root failed: %v", err)
	}

	// 强制语言集固定（不从 shared/langs 推导——shared 侧的 zh-HK 存在
	// 不构成模块级强制）
	want := map[string]bool{"zh-CN": true, "en-US": true}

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

// TestFamilySegmentGuardDetects 家族段守护自测：跨语言缺漏与未注册键
// 两方向都必须能红（守护逻辑自测先例 TestConsistencyLogicDetects）。
func TestFamilySegmentGuardDetects(t *testing.T) {
	// 跨语言不一致：zh-CN 有 10601、zh-HK 缺
	langs := map[string]map[int]bool{
		"zh-CN": {10601: true},
		"zh-HK": {},
		"en-US": {10601: true},
	}
	errs := familySegmentGuardErrors(langs)
	require.NotEmpty(t, errs)
	assert.Contains(t, strings.Join(errs, "\n"), "zh-HK", "缺漏语言应点名")

	// 未注册键：三语言同键 typo（10610 无码源）应被运行时注册表对拍抓出
	langs2 := map[string]map[int]bool{
		"zh-CN": {10610: true},
		"zh-HK": {10610: true},
		"en-US": {10610: true},
	}
	assert.NotEmpty(t, familySegmentGuardErrors(langs2), "全语言同键 typo 不应静默通过")

	// 健康：已注册且三语言一致（10601-10603 经家族包 init 注册）
	langs3 := map[string]map[int]bool{
		"zh-CN": {10601: true, 10602: true, 10603: true},
		"zh-HK": {10601: true, 10602: true, 10603: true},
		"en-US": {10601: true, 10602: true, 10603: true},
	}
	assert.Empty(t, familySegmentGuardErrors(langs3))
}

// familySegmentGuardErrors 家族域段词条的运行时对拍（豁免方向的真防线）：
//  1. 码存在性：家族段词条键必须在 xc 运行时注册表（家族仓包 init 注册，
//     本测试文件 blank import 触发装载）——全语言同键 typo 不再静默通过
//  2. 跨语言一致：各语言文件家族段键集合必须一致——漏译降级可红
func familySegmentGuardErrors(langs map[string]map[int]bool) []string {
	registered := map[int]bool{}
	for _, c := range xc.AllCodes() {
		registered[c.Code()] = true
	}

	var errs []string
	for lang, set := range langs {
		for code := range set {
			if _, fam := familyCodeSegments[code/100]; !fam {
				continue
			}
			if !registered[code] {
				errs = append(errs, fmt.Sprintf("%s: 家族段词条键 %d 未在运行时码表注册（家族仓码源对拍失败）", lang, code))
			}
		}
	}

	// 跨语言键集一致（语言名排序保证报告确定性）
	names := make([]string, 0, len(langs))
	for lang := range langs {
		names = append(names, lang)
	}
	sort.Strings(names)

	familySet := func(set map[int]bool) map[int]bool {
		fam := map[int]bool{}
		for code := range set {
			if _, ok := familyCodeSegments[code/100]; ok {
				fam[code] = true
			}
		}
		return fam
	}

	if len(names) == 0 {
		return errs
	}
	ref := familySet(langs[names[0]])
	for _, lang := range names[1:] {
		cur := familySet(langs[lang])
		for code := range ref {
			if !cur[code] {
				errs = append(errs, fmt.Sprintf("%s: 家族段词条键 %d 缺漏（其他语言在册）", lang, code))
			}
		}
		for code := range cur {
			if !ref[code] {
				errs = append(errs, fmt.Sprintf("%s: 家族段词条键 %d 多出（基准语言缺此键）", lang, code))
			}
		}
	}
	return errs
}
