// 号段结构守护：模块码位数分区纪律——5 位=自建模块（模序 11-99），
// 6 位=市场安装模块（前 3 位模序 100-999，.mooth-module.toml 安装标记为凭）。
// 模序=码/1000 两种位数统一，且与所在模块 README 首部 `ecode: Nxxxx`
// 声明段对拍。位数混入（自建用六位/市场用五位）、新码越段、声明漂移
// （缺声明/多声明/格式错/段越界）即红。10 段（10000-10999）是族平台
// 码专用段（shared 语义码 100xx/101xx 与框架域码），模块段从 11 起
// ——声明 10xxx 即红。无 internal/ecode 目录的模块不在守护面（与词
// 条守护同口径——持码模块才受段纪律约束）。
package archtest

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"server-api/testhelper"
)

// ecodeSegLineRe 模块 README 首部的号段声明行（模序段，如 `ecode: 10xxx`）。
var ecodeSegLineRe = regexp.MustCompile(`(?m)^\s*ecode:\s*(\d+)xxx\s*$`)

// moothModuleMarker 市场安装模块的安装前置声明文件（安装器与守护共同
// 的市场模块凭据——存在即市场形态）。
const moothModuleMarker = ".mooth-module.toml"

func TestModuleEcodeSegmentConsistency(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	if err != nil {
		t.Fatalf("find project root failed: %v", err)
	}
	violations, scanned := checkEcodeSegments(root)
	for _, v := range violations {
		t.Error(v)
	}
	if scanned < 3 {
		t.Fatalf("仅扫到 %d 个持码模块（应 ≥3：example/account/audit——fixture 失效防线）", scanned)
	}
}

// checkEcodeSegments 号段纪律检查体（真实仓与合成树共用）：位数按
// .mooth-module.toml 存在性强分——无标记（自建）仅容 5 位（模序 10-99），
// 有标记（市场安装）仅容 6 位（模序 100-999）；码前缀恒与 README
// 声明段对拍。
func checkEcodeSegments(root string) ([]string, int) {
	mods, err := filepath.Glob(filepath.Join(root, "modules", "*"))
	if err != nil {
		return []string{fmt.Sprintf("glob modules failed: %v", err)}, 0
	}

	var vs []string
	scanned := 0
	for _, mod := range mods {
		info, err := os.Stat(mod)
		if err != nil || !info.IsDir() {
			continue
		}
		name := filepath.Base(mod)
		files, err := filepath.Glob(filepath.Join(mod, "internal", "ecode", "*.go"))
		if err != nil || len(files) == 0 {
			continue // 守护面 = 持码模块
		}
		codes, dups, err := scanCodeCounts(files)
		if err != nil {
			vs = append(vs, err.Error())
			continue
		}
		for _, d := range dups {
			vs = append(vs, "码表重复: "+d)
		}
		if len(codes) == 0 {
			vs = append(vs, fmt.Sprintf("模块 %s 有 internal/ecode 但未扫到字面量码（码表失效或非字面量形态）", name))
			continue
		}
		scanned++

		market := isMarketModule(root, name)
		seg, segErrs := declaredSegmentOf(root, name, market)
		vs = append(vs, segErrs...)
		for code := range codes {
			digits := len(strconv.Itoa(code))
			if !market && digits != 5 {
				vs = append(vs, fmt.Sprintf("模块 %s 码 %d 非法位数（自建模块码恒五位；六位仅限市场安装模块）", name, code))
				continue
			}
			if market && digits != 6 {
				vs = append(vs, fmt.Sprintf("模块 %s 码 %d 非法位数（市场模块码恒六位；五位属自建段）", name, code))
				continue
			}
			if code/1000 != seg {
				vs = append(vs, fmt.Sprintf("模块 %s 码 %d 前缀与 README 声明段 %d 不符（模序=码/1000 应与声明段一致）", name, code, seg))
			}
		}
	}
	return vs, scanned
}

// isMarketModule 市场安装模块判定（模块根存在 .mooth-module.toml 安装前置声明）。
func isMarketModule(root, module string) bool {
	_, err := os.Stat(filepath.Join(root, "modules", module, moothModuleMarker))
	return err == nil
}

// declaredSegmentOf 解析模块 README 的号段声明段（纯函数，返回声明段与
// 违例集）；缺 README、缺声明行、声明不唯一、格式错、段越界（自建
// 10-99 / 市场 100-999）均入违例并返回 0（fail loud——段纪律唯一权威
// 是声明行）。
func declaredSegmentOf(root, module string, market bool) (int, []string) {
	data, err := os.ReadFile(filepath.Join(root, "modules", module, "README.md"))
	if err != nil {
		return 0, []string{fmt.Sprintf("模块 %s 缺 README（号段声明载体）: %v", module, err)}
	}
	matches := ecodeSegLineRe.FindAllStringSubmatch(string(data), -1)
	if len(matches) == 0 {
		return 0, []string{fmt.Sprintf("模块 %s README 缺号段声明行（首部 `ecode: Nxxxx`）", module)}
	}
	if len(matches) > 1 {
		return 0, []string{fmt.Sprintf("模块 %s README 号段声明行不唯一（%d 处）", module, len(matches))}
	}
	seg, err := strconv.Atoi(matches[0][1])
	if err != nil {
		return 0, []string{fmt.Sprintf("模块 %s 声明段解析失败: %v", module, err)}
	}
	// 声明段=模序：自建 11-99（5 位码，10 段属族平台码不开放模块）；
	// 市场 100-999（6 位码）
	lo, hi := 11, 99
	if market {
		lo, hi = 100, 999
	}
	if seg < lo || seg > hi {
		return 0, []string{fmt.Sprintf("模块 %s 声明段 %d 越模序区间（自建 11-99 / 市场 100-999；10 段属族平台码）", module, seg)}
	}
	return seg, nil
}

// —— 合成树单测：位数与 .mooth-module.toml 标记的绑定是强形态核心——自建
// 模块（无标记）用六位市场码、市场模块（带标记）用五位自建码都必须红；
// 反向两组对照防守护空转过严。合成树走与真实仓完全相同的
// checkEcodeSegments 路径。——

func TestEcodeSegmentSynthetic(t *testing.T) {
	cases := []struct {
		name       string
		segLine    string // README 声明行
		code       int    // ecode 字面量码
		withMarker bool   // 是否放 .mooth-module.toml 安装标记
		want       int    // 期望违例数
	}{
		{name: "自建模块五位码即合法", segLine: "ecode: 11xxx", code: 11001, want: 0},
		{name: "自建模块声明退役十段即红（段越界+前缀对拍双违例）", segLine: "ecode: 10xxx", code: 10001, want: 2},
		{name: "自建模块（无标记）六位市场码即红（声明段+位数双违例）", segLine: "ecode: 101xxx", code: 101001, want: 2},
		{name: "市场模块（带标记）六位码即合法", segLine: "ecode: 101xxx", code: 101001, withMarker: true, want: 0},
		{name: "市场模块（带标记）五位码即红（声明段+位数双违例）", segLine: "ecode: 12xxx", code: 12001, withMarker: true, want: 2},
		{name: "自建模块声明市场段（101xxx）即红", segLine: "ecode: 101xxx", code: 11001, want: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			buildEcodeModule(t, root, "demo", tc.segLine, tc.code, tc.withMarker)

			vs, scanned := checkEcodeSegments(root)
			if scanned != 1 {
				t.Fatalf("持码模块数 = %d, want 1（合成树 fixture 失效）", scanned)
			}
			if len(vs) != tc.want {
				t.Fatalf("违例数 = %d, want %d：%v", len(vs), tc.want, vs)
			}
		})
	}
}

// buildEcodeModule 构造持码模块的最小合成树：README 声明行 +
// internal/ecode 码表文件 +（可选）.mooth-module.toml 安装标记。
func buildEcodeModule(t *testing.T, root, module, segLine string, code int, withMarker bool) {
	t.Helper()

	dir := filepath.Join(root, "modules", module, "internal", "ecode")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir 合成模块树失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "modules", module, "README.md"),
		[]byte("# demo\n\n"+segLine+"\n"), 0o644); err != nil {
		t.Fatalf("写合成 README 失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "vars.go"),
		[]byte(fmt.Sprintf("package ecode\n\nvar ErrorDemo = xcode.NewWithMessage(%d, \"demo\")\n", code)), 0o644); err != nil {
		t.Fatalf("写合成码表失败: %v", err)
	}
	if withMarker {
		if err := os.WriteFile(filepath.Join(root, "modules", module, moothModuleMarker),
			[]byte("name = \"demo\"\n"), 0o644); err != nil {
			t.Fatalf("写合成安装标记失败: %v", err)
		}
	}
}

// TestForTestHooksNotInProduction 测试钩子红线守护：凡以 ForTest 结尾的
// 函数（ResetForTest / Unregister*ForTest / Set*ForTest 等复位与注入缝）
// 仅限测试代码调用——生产文件（非 _test.go）出现调用即红（注释升格为
// 机器红线；定义行不计，钩子本体在生产包定义是形态本身）。
func TestForTestHooksNotInProduction(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	if err != nil {
		t.Fatalf("find project root failed: %v", err)
	}
	dirs := []string{"internal", "shared", "modules"}
	for _, dir := range dirs {
		_ = filepath.Walk(filepath.Join(root, dir), func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") {
				return nil
			}
			if strings.HasSuffix(path, "_test.go") {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Errorf("读取 %s 失败: %v", path, err)
				return nil
			}
			for _, line := range strings.Split(string(data), "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "func ") {
					continue // 定义行（钩子本体在生产包定义是形态本身）
				}
				if m := forTestCallRe.FindStringSubmatch(line); m != nil {
					t.Errorf("%s 生产代码调用测试复位钩子 %s（仅限 _test.go）", path, m[1])
				}
			}
			return nil
		})
	}
}

// forTestCallRe 测试钩子的调用点：任何以 ForTest 结尾的函数调用
// （ResetForTest / Unregister*ForTest / Set*ForTest / Inject*ForTest …）。
var forTestCallRe = regexp.MustCompile(`\b(\w+ForTest)\(`)

// TestForTestCallRe 钉住守护正则的覆盖面：复位、反注册、注入三类钩子
// 调用都要命中；定义行同样命中正则（守护在匹配前按 `func ` 前缀跳过
// 定义行）；不以 ForTest 结尾的普通函数不命中。
func TestForTestCallRe(t *testing.T) {
	cases := []struct {
		line string
		want string // 命中时捕获的函数名；空=不命中
	}{
		{"\tregistry.ResetForTest()", "ResetForTest"},
		{"\tmqhelper.UnregisterProducerForTest(engine)", "UnregisterProducerForTest"},
		{"\tcore.SetSyncLockerForTest(nil)", "SetSyncLockerForTest"},
		{"\tcore.SetStringCacheOverrideForTest(c)", "SetStringCacheOverrideForTest"},
		{"\tsome.InjectFaultForTest(fn)", "InjectFaultForTest"},
		{"func ResetForTest() {", "ResetForTest"},
		{"func (r *repo) SetXForTest(v int) {", "SetXForTest"},
		{"\tforTestSuite(t)", ""},
		{"\tresetForTesting()", ""},
		{"\tx.ForTestHelper()", ""},
		{"// ResetForTest() 仅限测试调用", "ResetForTest"}, // 注释里的调用形态同样计入——宁多勿漏
	}
	for _, c := range cases {
		m := forTestCallRe.FindStringSubmatch(c.line)
		if c.want == "" {
			if m != nil {
				t.Errorf("%q 不应命中，实际捕获 %s", c.line, m[1])
			}
			continue
		}
		if m == nil || m[1] != c.want {
			t.Errorf("%q 应捕获 %s，实际 %v", c.line, c.want, m)
		}
	}
}
