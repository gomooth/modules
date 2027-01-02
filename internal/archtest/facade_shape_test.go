// facade 契约形状守护（两层规则，克隆安全）：
// ① 结构协议——对全部模块的 facade.go 生效：IFacade 接口块可定位且闭合、恰一行
//
//	fwmod.IFacade 嵌入、单例出口 var Facade IFacade = &facade{}。脚手架产出的门面天然
//	合规，只有手改破坏才红（与 R6–R8 模块协议守护同类）。
//
// ② 签名冻结——按模块登记：facadeFrozen 模块名 → 方法名 → 签名串，有段的模块查签名漂移 /
//
//	未登记方法 / 段内死条目。模板维护仓内所有模板门面须入表（零出口显式空段）、表无残留；
//	克隆仓自有模块默认不冻结（无段 + 有方法不红，日志列「未冻结门面」并指路），需要冻结时在
//	本目录 facade_frozen_local_test.go（升级不触碰的自有文件）的 init 里 freezeFacade 登记。
//
// 严格度判据复用 ruleGate 的 git remote 判定（FACADE_STRICT_GUARD 可强制开/关）。
// 守护为源文本对拍（不 import 被守护包，平台层零模块 import 兼容）；违规检测抽为纯函数
// facadeShapeViolations + 树级 checkFacadeTree，fixture 自测直调（同 TestConsistencyLogicDetects 先例）。
package archtest

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"server-api/testhelper"
)

// facadeFrozen 冻结清单：模块名 → 方法名 → 签名串（精确比较——方法行剥行内注释后须与
// 签名串全等，尾部任何漂移即红）。上游所有；克隆仓自有模块的段经 freezeFacade 登记。
var facadeFrozen = map[string]map[string]string{
	// account 段与 modules/account/facade.go 现状逐字对齐；演进签名须同步本表并过 fixture 自测。
	"account": {
		"UserGuard":              "UserGuard() []gin.HandlerFunc",
		"AdminGuard":             "AdminGuard() []gin.HandlerFunc",
		"OpenapiAuth":            "OpenapiAuth() []gin.HandlerFunc",
		"OpenapiAuthWithoutSign": "OpenapiAuthWithoutSign() []gin.HandlerFunc",
		"ParseOpenAPP":           "ParseOpenAPP(ctx context.Context) (OpenAPPBrief, error)",
		"UserBriefs":             "UserBriefs(ctx context.Context, ids ...int64) ([]UserBrief, error)",
		"HasAnyRole":             "HasAnyRole(ctx context.Context, userID int64, roles ...string) (bool, error)",
		"RoleName":               "RoleName(genre uint8) string",
	},
	// audit 显式空段：冻结、零出口——模板模块的门面一律入表，零出口也显式声明。
	"audit": {},
}

// facadeFrozenLocal 经 freezeFacade 本地登记过的模块名（残留段的归属依据）。
var facadeFrozenLocal = map[string]bool{}

// facadeFrozenUpstream / facadeFrozenLocalUpstream 上游冻结表的快照：包级变量初始化先于
// 任何 init() 执行，故快照早于克隆仓 facade_frozen_local_test.go 的 init 登记——夹具用例
// 只读快照，不随克隆者的本地登记漂移（守护的守护须自身克隆安全）。初始化表达式直接
// 引用两张活表，Go 的初始化依赖分析据此保证表先于快照就位。
var (
	facadeFrozenUpstream, facadeFrozenLocalUpstream = cloneFacadeFrozenOf(facadeFrozen, facadeFrozenLocal)
)

// freezeFacade 登记一个模块的冻结段（克隆仓在 facade_frozen_local_test.go 的 init 里调用）：
// 已有段则按键合并；同名方法签名不同则 panic（fail-loud）。
func freezeFacade(module string, seg map[string]string) {
	if facadeFrozen[module] == nil {
		facadeFrozen[module] = map[string]string{}
	}
	for name, sig := range seg {
		if old, ok := facadeFrozen[module][name]; ok && old != sig {
			panic(fmt.Sprintf("facade 冻结条目冲突：模块 %s 方法 %s 既有 %q 另登记 %q", module, name, old, sig))
		}
		facadeFrozen[module][name] = sig
	}
	facadeFrozenLocal[module] = true
}

const facadeStrictEnv = "FACADE_STRICT_GUARD"

type facadeViolationKind int

const (
	facadeStruct       facadeViolationKind = iota // 结构协议（接口块 / 嵌入行 / 单例）
	facadeDrift                                   // 冻结签名漂移
	facadeUnregistered                            // 未登记方法
	facadeStale                                   // 段内死条目
)

type facadeViolation struct {
	Module string
	Kind   facadeViolationKind
	Msg    string
}

func (v facadeViolation) String() string {
	return "modules/" + v.Module + "/facade.go: " + v.Msg
}

type facadeScan struct {
	Violations []string // 红
	Open       []string // 未冻结门面（克隆仓仅日志）
	Stale      []string // 残留上游段（克隆仓仅日志）
}

// facadeMethodLineRe 接口体内方法行识别：导出标识符（含下划线，防绕过）+ 左括号。
var facadeMethodLineRe = regexp.MustCompile(`^([A-Z][A-Za-z0-9_]*)\(`)

// facadeShapeViolations 返回单个门面文本的形状违规（纯函数，fixture 自测直调）：
// ① 接口块定位/闭合（结构）；② 嵌入行白名单——须恰一行 fwmod.IFacade（结构）；
// ③ 单例出口形态（结构）；④ 冻结签名漂移；⑤ 未登记方法（含下划线名）；
// ⑥ 段内死条目——冻结条目在接口里没有对应方法行。frozen 为 nil 按「零登记」处理，
// 由树级函数决定「未登记」是红还是降级为日志。
func facadeShapeViolations(text string, frozen map[string]string) []facadeViolation {
	var vs []facadeViolation

	startRe := regexp.MustCompile(`(?m)^type IFacade interface \{`)
	loc := startRe.FindStringIndex(text)
	if loc == nil {
		return append(vs, facadeViolation{Kind: facadeStruct, Msg: "未找到 type IFacade interface 声明——契约出口形态漂移"})
	}
	end := regexp.MustCompile(`(?m)^}`).FindStringIndex(text[loc[1]:])
	if end == nil {
		return append(vs, facadeViolation{Kind: facadeStruct, Msg: "IFacade 接口块未闭合"})
	}
	block := text[loc[1] : loc[1]+end[0]]

	seen := map[string]bool{}
	var embeds []string
	for _, line := range strings.Split(block, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			continue
		}
		if m := facadeMethodLineRe.FindStringSubmatch(trimmed); m != nil {
			name := m[1]
			seen[name] = true
			sig, ok := frozen[name]
			if !ok {
				vs = append(vs, facadeViolation{Kind: facadeUnregistered, Msg: fmt.Sprintf("facade 接口存在未登记方法 %s——新增跨模块出口须登记冻结段（登记制，防契约面无意识扩大；克隆仓在 facade_frozen_local_test.go 的 init 里 freezeFacade 登记）", name)})
				continue
			}
			actual := strings.TrimSpace(strings.SplitN(trimmed, "//", 2)[0])
			if actual != sig {
				vs = append(vs, facadeViolation{Kind: facadeDrift, Msg: fmt.Sprintf("facade 契约方法 %s 签名漂移：期望 %q 实际 %q——契约守护红灯，改签名须同步冻结段并重估全仓消费方", name, sig, actual)})
			}
			continue
		}
		// 非注释非方法行 = 嵌入行（剥行内注释取首个 token）
		embeds = append(embeds, strings.Fields(trimmed)[0])
	}
	if len(embeds) != 1 || embeds[0] != "fwmod.IFacade" {
		vs = append(vs, facadeViolation{Kind: facadeStruct, Msg: fmt.Sprintf("IFacade 嵌入行白名单违例：期望恰一行 fwmod.IFacade，实际 %d 行 %v——家族封印基座唯一，额外嵌入即扩面", len(embeds), embeds)})
	}
	if !strings.Contains(text, "var Facade IFacade = &facade{}") {
		vs = append(vs, facadeViolation{Kind: facadeStruct, Msg: "facade 单例出口 var Facade 形态漂移（测试替身唯一可换点契约）"})
	}

	stale := make([]string, 0, len(frozen))
	for name := range frozen {
		if !seen[name] {
			stale = append(stale, name)
		}
	}
	sort.Strings(stale)
	for _, name := range stale {
		vs = append(vs, facadeViolation{Kind: facadeStale, Msg: fmt.Sprintf("冻结条目 %s 在接口中不存在——方法已删除或改名须同步清理冻结段", name)})
	}
	return vs
}

// checkFacadeTree 扫描 <root>/modules/*/facade.go（R6 checkModuleProtocol 同款枚举：
// 跳 `.` / `_` 前缀与非目录；无 facade.go 的模块不扫）。结构协议一律进 Violations；
// 「未登记」在无段模块上按 strict 分流——严模式红（模板模块须入表）、宽模式降级为
// Open（每模块一条、带登记指路）。扫完后核对冻结表：没扫到的段——本地登记的红、
// 上游段严模式红 / 宽模式进 Stale。
func checkFacadeTree(root string, frozen map[string]map[string]string, local map[string]bool, strict bool) facadeScan {
	var scan facadeScan
	modDir := filepath.Join(root, "modules")
	entries, err := os.ReadDir(modDir)
	if err != nil {
		return facadeScan{Violations: []string{fmt.Sprintf("读 modules 失败: %v", err)}}
	}
	scanned := map[string]bool{}
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			continue // modules.go 清单文件与 Go 不可见目录非模块
		}
		raw, err := os.ReadFile(filepath.Join(modDir, name, "facade.go"))
		if err != nil {
			if os.IsNotExist(err) {
				continue // 无门面文件的模块不扫
			}
			scanned[name] = true // 门面文件在、只是读不出：只报读取失败，不再按「残留段」重复报
			scan.Violations = append(scan.Violations, fmt.Sprintf("modules/%s/facade.go 读取失败: %v", name, err))
			continue
		}
		scanned[name] = true
		seg, ok := frozen[name]
		unregistered := 0
		for _, v := range facadeShapeViolations(string(raw), seg) {
			if v.Kind == facadeUnregistered && !ok {
				unregistered++
				continue
			}
			v.Module = name
			scan.Violations = append(scan.Violations, v.String())
		}
		switch {
		case unregistered == 0:
		case strict:
			scan.Violations = append(scan.Violations, fmt.Sprintf("modules/%s/facade.go: 门面有 %d 个方法但未登记冻结段——模板模块须入表（零出口显式空段）", name, unregistered))
		default:
			scan.Open = append(scan.Open, fmt.Sprintf("modules/%s/facade.go: %d 个方法未冻结（要冻结在 facade_frozen_local_test.go 的 init 里 freezeFacade 登记）", name, unregistered))
		}
	}

	missing := make([]string, 0, len(frozen))
	for name := range frozen {
		if !scanned[name] {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	for _, name := range missing {
		if local[name] {
			scan.Violations = append(scan.Violations, fmt.Sprintf("本地冻结段 %s 无对应门面文件（模块已移除？删除该段）", name))
			continue
		}
		msg := fmt.Sprintf("冻结表残留段 %s（modules/ 下无对应 facade.go）", name)
		if strict {
			scan.Violations = append(scan.Violations, msg)
		} else {
			scan.Stale = append(scan.Stale, msg)
		}
	}
	return scan
}

// strictFacadeGuard 严模式判定：FACADE_STRICT_GUARD 强制开/关优先，缺省按 git remote
// 判模板维护仓；git 不可用按克隆仓宽模式执行并记日志——结构协议对克隆仓也必须照跑，
// 本守护永不 skip。
func strictFacadeGuard(t *testing.T) bool {
	t.Helper()
	strict, remoteErr := templateRepoDecision(t, facadeStrictEnv)
	if remoteErr != nil {
		t.Logf("facade 守护：无法读取 git remote（%v）——按克隆仓宽模式执行，强制严用 %s=1", remoteErr, facadeStrictEnv)
		return false
	}
	return strict
}

func TestFacadeShapeLocked(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)
	strict := strictFacadeGuard(t)
	mode := "宽（克隆仓：结构协议全模块生效，签名冻结只管有段的模块）"
	if strict {
		mode = "严（模板维护仓：模板门面须全部入表、表无残留）"
	}
	t.Logf("facade 守护模式：%s", mode)

	scan := checkFacadeTree(root, facadeFrozen, facadeFrozenLocal, strict)
	for _, v := range scan.Violations {
		t.Error(v)
	}
	if len(scan.Open) > 0 {
		t.Logf("未冻结门面（克隆仓默认开放）：%s", strings.Join(scan.Open, "；"))
	}
	if len(scan.Stale) > 0 {
		t.Logf("冻结表残留段（克隆仓仅日志）：%s", strings.Join(scan.Stale, "；"))
	}
	names := make([]string, 0, len(facadeFrozen))
	for name := range facadeFrozen {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, fmt.Sprintf("%s=%d", name, len(facadeFrozen[name])))
	}
	t.Logf("冻结面：%s", strings.Join(parts, " "))
}

// fixtureFacade 合规基线文本（fixture 自测用，结构同真实 facade.go 的接口块与单例出口形态）。
const fixtureFacade = `package account

type IFacade interface {
	fwmod.IFacade

	UserGuard() []gin.HandlerFunc
	AdminGuard() []gin.HandlerFunc
	OpenapiAuth() []gin.HandlerFunc
	OpenapiAuthWithoutSign() []gin.HandlerFunc
	ParseOpenAPP(ctx context.Context) (OpenAPPBrief, error)
	UserBriefs(ctx context.Context, ids ...int64) ([]UserBrief, error)
	HasAnyRole(ctx context.Context, userID int64, roles ...string) (bool, error)
	RoleName(genre uint8) string
}

var Facade IFacade = &facade{}`

// fixtureEmbedOnly 仅嵌入行的门面（脚手架产出形态）。
const fixtureEmbedOnly = `package audit

type IFacade interface {
	fwmod.IFacade

	// NOTE: 新增跨模块只读出口加在此处之前
}

var Facade IFacade = &facade{}`

// accountFrozenCopy account 段的上游快照副本（夹具基线；不读活表——克隆者可能已扩键）。
func accountFrozenCopy() map[string]string {
	out := map[string]string{}
	for k, v := range facadeFrozenUpstream["account"] {
		out[k] = v
	}
	return out
}

func vsText(vs []facadeViolation) string {
	parts := make([]string, 0, len(vs))
	for _, v := range vs {
		parts = append(parts, v.String())
	}
	return strings.Join(parts, "\n")
}

func TestFacadeShapeLogicDetects(t *testing.T) {
	frozen := accountFrozenCopy()

	t.Run("合规基线零违规", func(t *testing.T) {
		require.Empty(t, facadeShapeViolations(fixtureFacade, frozen))
	})
	t.Run("家族基座丢失被检出", func(t *testing.T) {
		broken := strings.Replace(fixtureFacade, "\tfwmod.IFacade\n", "", 1)
		require.NotEmpty(t, facadeShapeViolations(broken, frozen))
	})
	t.Run("额外嵌入扩面被检出", func(t *testing.T) {
		broken := strings.Replace(fixtureFacade, "\tfwmod.IFacade\n", "\tfwmod.IFacade\n\tother.IFacade\n", 1)
		require.NotEmpty(t, facadeShapeViolations(broken, frozen))
	})
	t.Run("下划线方法未登记被检出", func(t *testing.T) {
		broken := strings.Replace(fixtureFacade, "\tRoleName(genre uint8) string\n", "\tRoleName(genre uint8) string\n\tUser_Foo() error\n", 1)
		vs := facadeShapeViolations(broken, frozen)
		require.NotEmpty(t, vs)
		require.Contains(t, vsText(vs), "User_Foo")
	})
	t.Run("未登记常规方法被检出", func(t *testing.T) {
		broken := strings.Replace(fixtureFacade, "\tRoleName(genre uint8) string\n", "\tRoleName(genre uint8) string\n\tExtraThing() error\n", 1)
		vs := facadeShapeViolations(broken, frozen)
		require.NotEmpty(t, vs)
		require.Contains(t, vsText(vs), "ExtraThing")
	})
	t.Run("冻结签名漂移被检出", func(t *testing.T) {
		broken := strings.Replace(fixtureFacade, "\tUserGuard() []gin.HandlerFunc\n", "\tUserGuard() []gin.HandlerFunc2\n", 1)
		vs := facadeShapeViolations(broken, frozen)
		require.NotEmpty(t, vs)
		require.Contains(t, vsText(vs), "签名漂移")
	})
	t.Run("单例出口漂移被检出", func(t *testing.T) {
		broken := strings.Replace(fixtureFacade, "var Facade IFacade = &facade{}", "var Facade = &facade{}", 1)
		require.NotEmpty(t, facadeShapeViolations(broken, frozen))
	})
	t.Run("段内死条目被检出", func(t *testing.T) {
		frozen["Ghost"] = "Ghost() error"
		vs := facadeShapeViolations(fixtureFacade, frozen)
		require.Len(t, vs, 1)
		require.Equal(t, facadeStale, vs[0].Kind)
		require.Contains(t, vsText(vs), "Ghost")
	})
	t.Run("空段下任何方法即未登记", func(t *testing.T) {
		require.Empty(t, facadeShapeViolations(fixtureEmbedOnly, map[string]string{}))
		broken := strings.Replace(fixtureEmbedOnly, "\t// NOTE:", "\tFoo() error\n\t// NOTE:", 1)
		vs := facadeShapeViolations(broken, map[string]string{})
		require.Len(t, vs, 1)
		require.Equal(t, facadeUnregistered, vs[0].Kind)
		require.Contains(t, vsText(vs), "Foo")
	})
	t.Run("同名方法跨段不串", func(t *testing.T) {
		textA := "package a\n\ntype IFacade interface {\n\tfwmod.IFacade\n\n\tBriefs(ctx context.Context) ([]ABrief, error)\n}\n\nvar Facade IFacade = &facade{}"
		segA := map[string]string{"Briefs": "Briefs(ctx context.Context) ([]ABrief, error)"}
		segB := map[string]string{"Briefs": "Briefs(ctx context.Context) ([]BBrief, error)"}
		require.Empty(t, facadeShapeViolations(textA, segA))
		vs := facadeShapeViolations(textA, segB)
		require.NotEmpty(t, vs)
		require.Contains(t, vsText(vs), "签名漂移")
	})
}

func writeFacade(t *testing.T, root, module, text string) {
	t.Helper()
	dir := filepath.Join(root, "modules", module)
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "facade.go"), []byte(text), 0o644))
}

func facadeWithMethod(pkg, method string) string {
	return "package " + pkg + "\n\ntype IFacade interface {\n\tfwmod.IFacade\n\n\t" + method + "\n}\n\nvar Facade IFacade = &facade{}\n\ntype facade struct{ fwmod.Facade }\n"
}

func TestFacadeShapeTreeDetects(t *testing.T) {
	t.Run("两模块各自漂移各自红互不误报", func(t *testing.T) {
		root := t.TempDir()
		writeFacade(t, root, "a", facadeWithMethod("a", "Briefs(ctx context.Context) ([]ABrief, error)"))
		writeFacade(t, root, "b", facadeWithMethod("b", "Briefs(ctx context.Context) ([]BBrief, error)"))
		frozen := map[string]map[string]string{
			"a": {"Briefs": "Briefs(ctx context.Context) ([]ABrief, error)"},
			"b": {"Briefs": "Briefs(ctx context.Context) ([]BBrief, error)"},
		}
		require.Empty(t, checkFacadeTree(root, frozen, nil, true).Violations)

		writeFacade(t, root, "a", facadeWithMethod("a", "Briefs(ctx context.Context, x int) ([]ABrief, error)"))
		scan := checkFacadeTree(root, frozen, nil, true)
		require.Len(t, scan.Violations, 1)
		require.Contains(t, scan.Violations[0], "modules/a/")
		require.NotContains(t, scan.Violations[0], "modules/b/")
	})
	t.Run("无段有方法 strict 红 non-strict 进 open", func(t *testing.T) {
		root := t.TempDir()
		writeFacade(t, root, "c", facadeWithMethod("c", "Foo() error"))
		frozen := map[string]map[string]string{}

		strict := checkFacadeTree(root, frozen, nil, true)
		require.Len(t, strict.Violations, 1)
		require.Contains(t, strict.Violations[0], "c")
		require.Contains(t, strict.Violations[0], "须入表")
		require.Empty(t, strict.Open)

		wide := checkFacadeTree(root, frozen, nil, false)
		require.Empty(t, wide.Violations)
		require.Len(t, wide.Open, 1)
		require.Contains(t, wide.Open[0], "modules/c/")
		require.Contains(t, wide.Open[0], "freezeFacade")
	})
	t.Run("无段仅嵌入合规", func(t *testing.T) {
		root := t.TempDir()
		writeFacade(t, root, "d", fixtureEmbedOnly)
		for _, strict := range []bool{true, false} {
			scan := checkFacadeTree(root, map[string]map[string]string{}, nil, strict)
			require.Empty(t, scan.Violations)
			require.Empty(t, scan.Open)
		}
	})
	t.Run("残留上游段", func(t *testing.T) {
		root := t.TempDir()
		writeFacade(t, root, "a", fixtureEmbedOnly)
		frozen := map[string]map[string]string{"a": {}, "ghost": {"X": "X() error"}}
		strict := checkFacadeTree(root, frozen, nil, true)
		require.Len(t, strict.Violations, 1)
		require.Contains(t, strict.Violations[0], "残留段")
		require.Contains(t, strict.Violations[0], "ghost")
		wide := checkFacadeTree(root, frozen, nil, false)
		require.Empty(t, wide.Violations)
		require.Len(t, wide.Stale, 1)
		require.Contains(t, wide.Stale[0], "ghost")
	})
	t.Run("残留本地段两模式皆红", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(root, "modules"), 0o755)) // 空模块树：模块已移除、段还留着
		frozen := map[string]map[string]string{"ghost": {"X": "X() error"}}
		for _, strict := range []bool{true, false} {
			scan := checkFacadeTree(root, frozen, map[string]bool{"ghost": true}, strict)
			require.Len(t, scan.Violations, 1, "strict=%v", strict)
			require.Contains(t, scan.Violations[0], "本地冻结段")
			require.Contains(t, scan.Violations[0], "ghost")
		}
	})
	t.Run("点与下划线目录与无门面目录跳过", func(t *testing.T) {
		root := t.TempDir()
		writeFacade(t, root, "_x", facadeWithMethod("_x", "Foo() error"))
		writeFacade(t, root, ".y", facadeWithMethod("y", "Foo() error"))
		require.NoError(t, os.MkdirAll(filepath.Join(root, "modules", "nof"), 0o755))
		frozen := map[string]map[string]string{"nof": {}}
		scan := checkFacadeTree(root, frozen, nil, true)
		require.Len(t, scan.Violations, 1, "_x/.y 不扫；nof 无门面文件按残留上游段处理")
		require.Contains(t, scan.Violations[0], "nof")
	})
	t.Run("结构违规在无段模块也红", func(t *testing.T) {
		root := t.TempDir()
		writeFacade(t, root, "e", "package e\n\ntype IFacade interface {\n\tfwmod.IFacade\n\tother.IFacade\n}\n\nvar Facade IFacade = &facade{}\n")
		scan := checkFacadeTree(root, map[string]map[string]string{}, nil, false)
		require.Len(t, scan.Violations, 1)
		require.Contains(t, scan.Violations[0], "嵌入行白名单违例")
	})
	t.Run("读取失败报违规", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(root, "modules", "bad", "facade.go"), 0o755))
		scan := checkFacadeTree(root, map[string]map[string]string{"bad": {}}, nil, true)
		require.Len(t, scan.Violations, 1, "门面文件读不出只报读取失败，不再误报「残留段」（文件在、只是读不了）")
		require.Contains(t, scan.Violations[0], "读取失败")
		require.Contains(t, scan.Violations[0], "bad")
	})
}

// cloneFacadeFrozenOf 深拷贝两张表（freezeFacade 会就地改内部 map，保存/复原都走拷贝）。
func cloneFacadeFrozenOf(frozen map[string]map[string]string, local map[string]bool) (map[string]map[string]string, map[string]bool) {
	frozenCopy := map[string]map[string]string{}
	for m, seg := range frozen {
		c := map[string]string{}
		for k, v := range seg {
			c[k] = v
		}
		frozenCopy[m] = c
	}
	localCopy := map[string]bool{}
	for m, v := range local {
		localCopy[m] = v
	}
	return frozenCopy, localCopy
}

// snapshotFacadeFrozen 深拷贝保存活表（冻结表 + 本地标记），返回复原函数。
func snapshotFacadeFrozen() (restore func()) {
	return useFacadeFrozen(facadeFrozen, facadeFrozenLocal)
}

// usePristineFacadeFrozen 把活表换成上游快照的副本、返回复原函数——夹具用例在副本上演练
// freezeFacade：既不读克隆者的本地登记，也不把它改坏。
func usePristineFacadeFrozen() (restore func()) {
	return useFacadeFrozen(facadeFrozenUpstream, facadeFrozenLocalUpstream)
}

// useFacadeFrozen 深拷贝 target 两表写入包级变量，返回把先前的活表复原回去的函数。
func useFacadeFrozen(frozen map[string]map[string]string, local map[string]bool) (restore func()) {
	savedFrozen, savedLocal := cloneFacadeFrozenOf(facadeFrozen, facadeFrozenLocal)
	nextFrozen, nextLocal := cloneFacadeFrozenOf(frozen, local)
	facadeFrozen, facadeFrozenLocal = nextFrozen, nextLocal
	return func() { facadeFrozen, facadeFrozenLocal = savedFrozen, savedLocal }
}

func TestFreezeFacade(t *testing.T) {
	t.Run("合并进上游段", func(t *testing.T) {
		t.Cleanup(usePristineFacadeFrozen())
		before := len(facadeFrozen["account"])
		freezeFacade("account", map[string]string{"Foo": "Foo() error"})
		require.Len(t, facadeFrozen["account"], before+1)
		require.Equal(t, "UserGuard() []gin.HandlerFunc", facadeFrozen["account"]["UserGuard"])
		require.Equal(t, "Foo() error", facadeFrozen["account"]["Foo"])
		require.True(t, facadeFrozenLocal["account"])
	})
	t.Run("新模块段", func(t *testing.T) {
		t.Cleanup(usePristineFacadeFrozen())
		freezeFacade("zzfixture", map[string]string{"ZzzMethod": "ZzzMethod() error"})
		require.Equal(t, "ZzzMethod() error", facadeFrozen["zzfixture"]["ZzzMethod"])
		require.True(t, facadeFrozenLocal["zzfixture"])
	})
	t.Run("签名冲突 panic", func(t *testing.T) {
		t.Cleanup(usePristineFacadeFrozen())
		require.PanicsWithValue(t, "facade 冻结条目冲突：模块 account 方法 UserGuard 既有 \"UserGuard() []gin.HandlerFunc\" 另登记 \"UserGuard() int\"", func() {
			freezeFacade("account", map[string]string{"UserGuard": "UserGuard() int"})
		})
	})
	t.Run("重复登记幂等", func(t *testing.T) {
		t.Cleanup(usePristineFacadeFrozen())
		seg := map[string]string{"ZzzMethod": "ZzzMethod() error"}
		freezeFacade("zzfixture", seg)
		before := len(facadeFrozen["zzfixture"])
		require.NotPanics(t, func() { freezeFacade("zzfixture", seg) })
		require.Equal(t, before, len(facadeFrozen["zzfixture"]))
	})
}

// TestFacadeFixturesCloneSafe 夹具自身的克隆安全（守护的守护）：克隆者在本地文件登记自有模块段、
// 给 account 扩键之后，模板自带夹具用例的前提不得漂移——夹具基线读上游快照而非活表，
// freezeFacade 的演练在上游快照的副本上做、模块名用不可能与真实模块撞车的合成名。
func TestFacadeFixturesCloneSafe(t *testing.T) {
	t.Cleanup(snapshotFacadeFrozen())
	// 模拟克隆仓本地登记（facade_frozen_local_test.go 的 init 会做的事）：
	// account 扩一个出口 + 下游真实形态的 release 段（与夹具曾用的名字同形、签名不同）
	freezeFacade("account", map[string]string{"Extra": "Extra() error"})
	freezeFacade("release", map[string]string{"Publish": "Publish(ctx context.Context, changeID, actorID uint) (uint, error)"})

	t.Run("夹具基线取上游快照", func(t *testing.T) {
		frozen := accountFrozenCopy()
		require.Len(t, frozen, len(facadeFrozenUpstream["account"]))
		require.NotContains(t, frozen, "Extra")
		require.Empty(t, facadeShapeViolations(fixtureFacade, frozen))
	})
	t.Run("演练用例在上游快照副本上做", func(t *testing.T) {
		restore := usePristineFacadeFrozen()
		defer restore()
		require.NotPanics(t, func() {
			freezeFacade("zzfixture", map[string]string{"ZzzMethod": "ZzzMethod() error"})
		})
		require.Len(t, facadeFrozen["zzfixture"], 1)
		require.NotContains(t, facadeFrozen, "release", "副本不含克隆者的本地登记")
	})
}

func TestStrictFacadeGuardDecision(t *testing.T) {
	t.Setenv(facadeStrictEnv, "1")
	require.True(t, strictFacadeGuard(t))
	t.Setenv(facadeStrictEnv, "0")
	require.False(t, strictFacadeGuard(t))
}
