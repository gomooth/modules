// Package archtest 架构守护测试：import 白名单红线，防模块化单体的边界风化。
// 规则集即 的 import 白名单表——违规即红，CI 非 negotiable。
package archtest

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"server-api/testhelper"
)

var (
	moduleRe  = regexp.MustCompile(`^server-api/modules/([^/]+)`)
	faceRe    = regexp.MustCompile(`^server-api/modules/([^/]+)/(userapi|adminapi|openapi|consumer)(/.+)?$`)
	serviceRe = regexp.MustCompile(`^server-api/modules/([^/]+)/internal/service/`)
)

// loadDeps 的 import 图经包级 sync.Once 一次加载、多守护复用：
// 同包多条守护各自调用本函数时只执行一次 go list（包级加载开销从 O(守护数) 收敛到 O(1)），
// 加载失败随 depsErr 缓存、后续每次调用同样 Fatal（守护不因缓存而放过失败）。
// 返回 map 为共享缓存，调用方不得修改（含就地 sort/append）。
var (
	depsOnce  sync.Once
	depsCache map[string][]string
	depsErr   error
)

// loadDeps 一次 go list 取全模块直接 import 图：pkg → 直接依赖（仅本仓包，不含测试文件）。
// 规则作用于直接 import（白名单本意）：经 facade 根包的合法引用，其传递闭包
// 必然包含对方模块的内部包（Go 语义），不构成违规。
// 注意：go list 必须在仓库根执行（测试进程 cwd 是包目录，./... 会空转）。
func loadDeps(t *testing.T) map[string][]string {
	t.Helper()

	depsOnce.Do(func() {
		root, err := testhelper.FindProjectRoot()
		if err != nil {
			depsErr = fmt.Errorf("find project root failed: %w", err)
			return
		}

		cmd := exec.Command("go", "list", "-f",
			`{{.ImportPath}}{{"\t"}}{{join .Imports " "}}`, "./...")
		cmd.Dir = root
		out, err := cmd.Output()
		if err != nil {
			depsErr = err
			return
		}

		deps := make(map[string][]string)
		for _, line := range strings.Split(string(out), "\n") {
			if line == "" {
				continue
			}
			parts := strings.SplitN(line, "\t", 2)
			pkg := parts[0]
			var ds []string
			if len(parts) == 2 {
				for _, d := range strings.Fields(parts[1]) {
					if strings.HasPrefix(d, "server-api/") {
						ds = append(ds, d)
					}
				}
			}
			deps[pkg] = ds
		}
		depsCache = deps
	})

	if depsErr != nil {
		t.Fatalf("go list failed: %v", depsErr)
	}
	return depsCache
}

// faceOf 判断包是否为面（userapi/adminapi/openapi/consumer 的根包或子包；
// consumer 按约定平铺，modules/<m>/consumer 根包即叶子包），返回其模块名与面名。
func faceOf(pkg string) (module, face string, ok bool) {
	m := faceRe.FindStringSubmatch(pkg)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

// TestPlatformNoModuleImport 守护 R1：平台层 internal/* 禁止 import 任何模块（零例外）。
func TestPlatformNoModuleImport(t *testing.T) {
	for pkg, ds := range loadDeps(t) {
		if !strings.HasPrefix(pkg, "server-api/internal/") {
			continue
		}
		for _, d := range ds {
			if strings.HasPrefix(d, "server-api/modules") {
				t.Errorf("平台包 %s 依赖了模块 %s（internal/* 零模块 import）", pkg, d)
			}
		}
	}
}

// TestCrossModuleOnlyFacade 守护 R2：模块间只准 import 对方 facade 根包（server-api/modules/<name> 精确路径），
// 任何子包（internal/面）跨模块 import 即违规。cmd/（装配层）与 modules 根清单豁免。
func TestCrossModuleOnlyFacade(t *testing.T) {
	for pkg, ds := range loadDeps(t) {
		if strings.HasPrefix(pkg, "server-api/cmd/") || pkg == "server-api/modules" {
			continue
		}
		selfModule := ""
		if m := moduleRe.FindStringSubmatch(pkg); m != nil {
			selfModule = m[1]
		}
		for _, d := range ds {
			m := moduleRe.FindStringSubmatch(d)
			if m == nil || m[1] == selfModule {
				continue
			}
			// 跨模块：仅 facade 根包合法
			if d == "server-api/modules/"+m[1] {
				continue
			}
			t.Errorf("%s 跨模块 import 了 %s（模块间只准 import 对方 facade 根包）", pkg, d)
		}
	}
}

// R3：能力包互不依赖（同模块内 internal/service/* 各面隔离）。
// 面无关提升位例外：面段包（internal/service/<面段>/<域>）依赖面无关包
// （internal/service/<域>）单向合法——rules「多面共用的 service 逻辑提升到
// 面无关位置」；面无关包反向依赖任何 service 包仍违例（提升位无下游）。
func checkServicePackagesIsolated(deps map[string][]string) []string {
	var violations []string
	for pkg, ds := range deps {
		pDepth := serviceDepth(pkg)
		if pDepth == 0 {
			continue
		}
		for _, d := range ds {
			if d == pkg {
				continue
			}
			dDepth := serviceDepth(d)
			if dDepth == 0 {
				continue
			}
			if pDepth == 2 && dDepth == 1 {
				continue // 面段 → 面无关：合法提升方向
			}
			violations = append(violations,
				fmt.Sprintf("能力包 %s 依赖了兄弟能力包 %s（internal/service/* 互不依赖；仅面段→面无关提升方向合法）", pkg, d))
		}
	}
	return violations
}

// serviceDepth 返回包在 internal/service/ 之下的段数（1=面无关域包、
// 2=面段域包、0=不在 service 子树）。
func serviceDepth(pkg string) int {
	m := serviceRe.FindStringSubmatch(pkg)
	if m == nil {
		return 0
	}
	rest := strings.TrimPrefix(pkg, m[0])
	if rest == "" {
		return 0
	}
	return strings.Count(rest, "/") + 1
}

func TestServicePackagesIsolated(t *testing.T) {
	if vs := checkServicePackagesIsolated(loadDeps(t)); len(vs) > 0 {
		for _, v := range vs {
			t.Error(v)
		}
	}
}

// TestCheckServicePackagesIsolatedSynthetic 合成图单测：钉死提升方向豁免与双向违例（防守护回退到全量互斥漏归一、
// 或放宽到无向豁免漏反向依赖）。
func TestCheckServicePackagesIsolatedSynthetic(t *testing.T) {
	deps := map[string][]string{
		// 面段 → 面无关：合法提升（归一消费方向）
		"server-api/modules/account/internal/service/user/auth": {
			"server-api/modules/account/internal/service/auth",
		},
		// 面段 → 面段（跨域）：违例
		"server-api/modules/account/internal/service/admin/user": {
			"server-api/modules/account/internal/service/admin/file",
		},
		// 面无关 → 面段：反向依赖违例（提升位不得有下游）
		"server-api/modules/example/internal/service/auth": {
			"server-api/modules/example/internal/service/user/auth",
		},
		// 非 service 包不参与
		"server-api/modules/example/internal/dao": {
			"server-api/modules/example/internal/service/auth",
		},
	}
	vs := checkServicePackagesIsolated(deps)
	if len(vs) != 2 {
		t.Fatalf("应恰有 2 处违例（面段→面段、面无关→面段），实际 %d：%v", len(vs), vs)
	}
}

// checkFacesDoNotImportFaces 实现 R4：面间互不 import（任何模块的面，包括同模块）。
// 同面族豁免：同 module + 同 face 的根包/子包互引合法（如 userapi 根 import 自己的 userapi/helper）。
// 返回违规描述列表。
func checkFacesDoNotImportFaces(deps map[string][]string) []string {
	var violations []string
	for pkg, ds := range deps {
		pModule, pFace, pOK := faceOf(pkg)
		if !pOK {
			continue
		}
		for _, d := range ds {
			dModule, dFace, dOK := faceOf(d)
			if dOK && (dModule != pModule || dFace != pFace) {
				violations = append(violations,
					fmt.Sprintf("面 %s import 了其他面 %s（面间互不 import）", pkg, d))
			}
		}
	}
	return violations
}

// TestFacesDoNotImportFaces 守护 R4：面间互不 import（任何模块的面，包括同模块；同面族根/子包互引豁免）。
func TestFacesDoNotImportFaces(t *testing.T) {
	if vs := checkFacesDoNotImportFaces(loadDeps(t)); len(vs) > 0 {
		for _, v := range vs {
			t.Error(v)
		}
	}
}

// checkBusinessNoFaceImport 实现 R5：业务包（modules/*/internal/**）不依赖任何面。
// 面含根包（consumer 平铺叶子即根包形态），核心红线 core→consumer 由此机器强制。返回违规描述列表。
func checkBusinessNoFaceImport(deps map[string][]string) []string {
	var violations []string
	for pkg, ds := range deps {
		if !strings.HasPrefix(pkg, "server-api/modules/") ||
			!strings.Contains(pkg, "/internal/") {
			continue
		}
		for _, d := range ds {
			if _, _, ok := faceOf(d); ok {
				violations = append(violations,
					fmt.Sprintf("业务包 %s 依赖了面 %s（core/service/dao/model 不得依赖面）", pkg, d))
			}
		}
	}
	return violations
}

// TestBusinessNoFaceImport 守护 R5：业务包（modules/*/internal/**）不依赖任何面。
func TestBusinessNoFaceImport(t *testing.T) {
	if vs := checkBusinessNoFaceImport(loadDeps(t)); len(vs) > 0 {
		for _, v := range vs {
			t.Error(v)
		}
	}
}

// —— 合成图单测：钉死面根包覆盖（faceRe 曾要求面名后跟 `/` 导致根包永不匹配）与同面族豁免，
// 防守护空转回退。合成 deps 带 server-api/modules/ 前缀以走真实过滤路径。——

func TestCheckBusinessNoFaceImportSynthetic(t *testing.T) {
	cases := []struct {
		name string
		deps map[string][]string
		want int
	}{
		{
			name: "core 依赖 consumer 面根包（平铺叶子形态）即违规",
			deps: map[string][]string{
				"server-api/modules/examplemod/internal/core": {"server-api/modules/examplemod/consumer"},
			},
			want: 1,
		},
		{
			name: "core 依赖 consumer 子包仍违规（既有语义不回退）",
			deps: map[string][]string{
				"server-api/modules/examplemod/internal/core": {"server-api/modules/examplemod/consumer/handler"},
			},
			want: 1,
		},
		{
			name: "依赖非面壳不违规",
			deps: map[string][]string{
				"server-api/modules/examplemod/internal/core": {"server-api/modules/examplemod/internal/dao"},
			},
			want: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if vs := checkBusinessNoFaceImport(tc.deps); len(vs) != tc.want {
				t.Fatalf("违规数 = %d, want = %d：%v", len(vs), tc.want, vs)
			}
		})
	}
}

func TestCheckFacesDoNotImportFacesSynthetic(t *testing.T) {
	cases := []struct {
		name string
		deps map[string][]string
		want int
	}{
		{
			name: "consumer 面根包 import 他面（跨面）即违规",
			deps: map[string][]string{
				"server-api/modules/examplemod/consumer": {"server-api/modules/examplemod/userapi"},
			},
			want: 1,
		},
		{
			name: "userapi 面根包 import 自己的子包豁免（同面族）",
			deps: map[string][]string{
				"server-api/modules/examplemod/userapi": {"server-api/modules/examplemod/userapi/helper/x"},
			},
			want: 0,
		},
		{
			name: "userapi 子包 import 兄弟面 consumer 子包仍违规（既有语义不回退）",
			deps: map[string][]string{
				"server-api/modules/examplemod/userapi/helper/x": {"server-api/modules/examplemod/consumer/handler"},
			},
			want: 1,
		},
		{
			name: "跨模块同面名仍违规（豁免按 module+face 双维度，非仅面名）",
			deps: map[string][]string{
				"server-api/modules/examplemod/userapi": {"server-api/modules/othermod/userapi"},
			},
			want: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if vs := checkFacesDoNotImportFaces(tc.deps); len(vs) != tc.want {
				t.Fatalf("违规数 = %d, want = %d：%v", len(vs), tc.want, vs)
			}
		})
	}
}

// SECTION: R6/R7/R8 模块协议守护（源码文本扫描）

// 与 R1-R5 的 import 图机制不同，这三条管「import 路径合法但用途违规」的文本级红线：
// 手建目录漏 var Module 协议、清单外消费他模块 .Module、测试外换 .Facade 替身。

// 模块协议三条判定正则（R6 别名无关：\w+ 匹配任意 import 别名；R8 的 [^=] 排除 == 比较）。
// R7 的 [^[] 排除泛型函数调用形态 `pkg.Module[T](...)`——声明式模块配置的读侧
// 平台 API（config.Module[T]，docs/configuration.md「声明式结构体」记载形态），
// 限定符是平台包而非模块根包，不属跨模块单例引用；R7 守护的是 `模块根包.Module`
// 单例（fwmod.IModule var）逃出清单。
var (
	moduleRootVarRe = regexp.MustCompile(`(?m)^var Module \w+\.IModule`)
	moduleRefRe     = regexp.MustCompile(`\w+\.Module\b[^[]`)
	facadeAssignRe  = regexp.MustCompile(`\.Facade\s*=[^=]`)
)

// projectRoot 定位真实仓根（R6-R8 的 check 以 root 为扫描起点；合成用例则传临时目录）。
func projectRoot(t *testing.T) string {
	t.Helper()
	root, err := testhelper.FindProjectRoot()
	if err != nil {
		t.Fatalf("find project root failed: %v", err)
	}
	return root
}

// checkModuleProtocol 实现 R6：
// modules/*/ 每个模块根包必须暴露 `var Module <别名>.IModule`（mooth 产出即携带；
// 漏了它 = 手建目录绕过协议，清单无从装配）。逐模块目录聚合读根包非 _test.go 的
// .go 文件，任一命中即合规（Go 不可见的 `.`/`_` 前缀目录不算模块）。返回违规描述列表。
func checkModuleProtocol(root string) []string {
	var violations []string
	modDir := filepath.Join(root, "modules")
	entries, err := os.ReadDir(modDir)
	if err != nil {
		return append(violations, fmt.Sprintf("读 %s 失败: %v", modDir, err))
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || strings.HasPrefix(e.Name(), "_") {
			continue // modules.go 清单文件与 Go 不可见目录非模块
		}
		rootFiles, err := os.ReadDir(filepath.Join(modDir, e.Name()))
		if err != nil {
			violations = append(violations, fmt.Sprintf("读模块 %s 根包目录失败: %v", e.Name(), err))
			continue
		}
		declared := false
		for _, f := range rootFiles {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") {
				continue
			}
			data, err := os.ReadFile(filepath.Join(modDir, e.Name(), f.Name()))
			if err != nil {
				violations = append(violations, fmt.Sprintf("读 %s 失败: %v", f.Name(), err))
				continue
			}
			if moduleRootVarRe.Match(data) {
				declared = true
				break
			}
		}
		if !declared {
			violations = append(violations, fmt.Sprintf(
				"模块 %s 根包未声明 var Module <别名>.IModule", e.Name()))
		}
	}
	return violations
}

// TestModuleRootProtocol 守护 R6：modules/*/ 每个模块根包必须暴露 var Module。
func TestModuleRootProtocol(t *testing.T) {
	if vs := checkModuleProtocol(projectRoot(t)); len(vs) > 0 {
		for _, v := range vs {
			t.Error(v)
		}
	}
}

// checkModuleUsageOutsideManifest 实现 R7：
// modules/modules.go 清单是 Module 唯一合法消费点——清单之外的 modules/ 源码出现
// `包名.Module` 限定引用即违规（泛型函数调用 `pkg.Module[T]` 除外——声明式模块
// 配置读侧平台 API）；_test.go 不参与。返回违规描述列表。
func checkModuleUsageOutsideManifest(root string) []string {
	var violations []string
	manifest := filepath.Join(root, "modules", "modules.go")
	err := filepath.WalkDir(filepath.Join(root, "modules"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(d.Name(), "_") {
				return fs.SkipDir
			}
			return nil
		}
		if path == manifest || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if moduleRefRe.Match(data) {
			violations = append(violations, fmt.Sprintf(
				"%s 引用了模块级 Module（清单 modules.go 之外禁用）",
				strings.TrimPrefix(path, root+string(filepath.Separator))))
		}
		return nil
	})
	if err != nil {
		violations = append(violations, fmt.Sprintf("扫描 modules/ 失败: %v", err))
	}
	return violations
}

// TestModuleUsageOnlyInManifest 守护 R7：清单外源码禁止引用他模块 .Module。
func TestModuleUsageOnlyInManifest(t *testing.T) {
	if vs := checkModuleUsageOutsideManifest(projectRoot(t)); len(vs) > 0 {
		for _, v := range vs {
			t.Error(v)
		}
	}
}

// checkFacadeAssignOutsideTests 实现 R8：
// 包级 Facade var 是测试替身唯一换点——非 _test.go 源码对 `.Facade` 赋值即违规
// （== 比较与取值读取不命中）。扫全仓 .go 源码（跳过 .git 等隐藏目录与 vendor）。
// 返回违规描述列表。
func checkFacadeAssignOutsideTests(root string) []string {
	var violations []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "vendor") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if facadeAssignRe.Match(data) {
			violations = append(violations, fmt.Sprintf(
				"%s 对 .Facade 赋值（替身仅 _test.go 可换）",
				strings.TrimPrefix(path, root+string(filepath.Separator))))
		}
		return nil
	})
	if err != nil {
		violations = append(violations, fmt.Sprintf("扫描仓库失败: %v", err))
	}
	return violations
}

// TestFacadeAssignOnlyInTests 守护 R8：非测试源码禁止对 .Facade 赋值。
func TestFacadeAssignOnlyInTests(t *testing.T) {
	if vs := checkFacadeAssignOutsideTests(projectRoot(t)); len(vs) > 0 {
		for _, v := range vs {
			t.Error(v)
		}
	}
}

// SECTION: 合成树单测（R6/R7/R8）

// 这三条守护是源码文本扫描（与 R1-R5 的 import 图不同机制），合成用例把假模块
// 源码落盘临时目录、以该目录为 root 走真实扫描路径，钉死判定语义（豁免边界与
// 防误报），防守护空转回退。

// writeSyntheticTree 把 rel→content 的文件集落盘到 root 下（rel 以 / 分隔，自动建目录）。
func writeSyntheticTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("建目录 %s 失败: %v", rel, err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("写文件 %s 失败: %v", rel, err)
		}
	}
}

func TestCheckModuleProtocolSynthetic(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  int
	}{
		{
			name: "根包含 var Module fwmod.IModule（V4 形态）即通过",
			files: map[string]string{
				"modules/demo/demo.go": "package demo\n\nvar Module fwmod.IModule = &module{}\n",
			},
			want: 0,
		},
		{
			name: "只含 V3 形态 func Register() 而无 var Module 即违规",
			files: map[string]string{
				"modules/demo/demo.go": "package demo\n\nfunc Register() {}\n",
			},
			want: 1,
		},
		{
			name: "import 别名不同仍命中（别名无关），且散落在根包另一文件（根包聚合判定）",
			files: map[string]string{
				"modules/demo/demo.go":      "package demo\n\nfunc Register() {}\n",
				"modules/demo/lifecycle.go": "package demo\n\nvar Module mfw.IModule = &module{}\n",
			},
			want: 0,
		},
		{
			name: "var Module 仅出现在 _test.go 仍违规（测试文件不参与协议判定）",
			files: map[string]string{
				"modules/demo/demo.go":      "package demo\n\nfunc Register() {}\n",
				"modules/demo/demo_test.go": "package demo\n\nvar Module fwmod.IModule = &module{}\n",
			},
			want: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeSyntheticTree(t, root, tc.files)
			if vs := checkModuleProtocol(root); len(vs) != tc.want {
				t.Fatalf("违规数 = %d, want = %d：%v", len(vs), tc.want, vs)
			}
		})
	}
}

func TestCheckModuleUsageOutsideManifestSynthetic(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  int
	}{
		{
			name: "模块源码含 account.Module 即违规",
			files: map[string]string{
				"modules/example/x.go": "package example\n\nvar _ = account.Module\n",
			},
			want: 1,
		},
		{
			name: "清单 modules/modules.go 含同串豁免（Module 唯一合法消费点）",
			files: map[string]string{
				"modules/modules.go": "package modules\n\nvar all = []fwmod.IModule{account.Module}\n",
			},
			want: 0,
		},
		{
			name: "internal 子包含同串同样违规（WalkDir 递归扫描）",
			files: map[string]string{
				"modules/example/internal/core/core.go": "package core\n\nvar _ = account.Module\n",
			},
			want: 1,
		},
		{
			name: "裸 Module.Register()（同包自引）不违规",
			files: map[string]string{
				"modules/example/example.go": "package example\n\nfunc boot() { Module.Register() }\n",
			},
			want: 0,
		},
		{
			name: "fwmod.IModule / registry.IModule 类型引用不违规（防误报）",
			files: map[string]string{
				"modules/example/example.go": "package example\n\nvar _ fwmod.IModule\nvar _ registry.IModule\n",
			},
			want: 0,
		},
		{
			name: "_test.go 含同串豁免",
			files: map[string]string{
				"modules/example/example_test.go": "package example\n\nfunc TestBoot(t *testing.T) { example.Module.Register() }\n",
			},
			want: 0,
		},
		{
			name: "config.Module[Config](...) 泛型调用不违规（声明式配置读侧平台 API，非单例引用）",
			files: map[string]string{
				"modules/example/internal/helper/cfg.go": "package helper\n\nfunc on() bool {\n\tcfg, ok := config.Module[Config](\"example\")\n\treturn ok && cfg.On\n}\n",
			},
			want: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeSyntheticTree(t, root, tc.files)
			if vs := checkModuleUsageOutsideManifest(root); len(vs) != tc.want {
				t.Fatalf("违规数 = %d, want = %d：%v", len(vs), tc.want, vs)
			}
		})
	}
}

func TestCheckFacadeAssignOutsideTestsSynthetic(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  int
	}{
		{
			name: "非测试源码含 account.Facade = stub 即违规",
			files: map[string]string{
				"modules/example/x.go": "package example\n\nfunc swap() { account.Facade = stub }\n",
			},
			want: 1,
		},
		{
			name: "_test.go 含同串豁免（替身仅测试可换）",
			files: map[string]string{
				"modules/example/facade_stub_test.go": "package example\n\nfunc swap() { account.Facade = stub }\n",
			},
			want: 0,
		},
		{
			name: "x := account.Facade（取值非赋值）不违规",
			files: map[string]string{
				"modules/example/x.go": "package example\n\nfunc read() { x := account.Facade; _ = x }\n",
			},
			want: 0,
		},
		{
			name: "account.Facade == old 相等比较不违规（[^=] 防误报）",
			files: map[string]string{
				"modules/example/x.go": "package example\n\nfunc eq() bool { return account.Facade == old }\n",
			},
			want: 0,
		},
		{
			name: "模块自身 var Facade 声明不违规（无点前缀）",
			files: map[string]string{
				"modules/account/facade.go": "package account\n\nvar Facade IFacade = &facade{}\n",
			},
			want: 0,
		},
		{
			name: "modules/ 之外的全仓源码同样违规（全仓扫描）",
			files: map[string]string{
				"cmd/server/wire.go": "package main\n\nfunc init() { account.Facade = stub }\n",
			},
			want: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeSyntheticTree(t, root, tc.files)
			if vs := checkFacadeAssignOutsideTests(root); len(vs) != tc.want {
				t.Fatalf("违规数 = %d, want = %d：%v", len(vs), tc.want, vs)
			}
		})
	}
}

// TestFaceShellNoPortMiddlewareUse 守护 R9：模块面壳禁挂面级中间件（零 router.Use）——
// 面级件归端口装配（openapi 面住 internal/server/openapiport；user/admin
// 经 registry.RegisterPortMiddleware 注册、端口 setup 取挂），面壳只组合
// 域 Register 与受保护组。gin Use 只覆盖后续注册的路由、面挂载序 =
// modules.go 清单序（mooth 字母序）不可依赖——字母序先于 account 的面
// 曾静默丢端口缓存（根除的语义分叉，守护防回潮）。
func TestFaceShellNoPortMiddlewareUse(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	if err != nil {
		t.Fatalf("find project root: %v", err)
	}

	patterns := []string{
		"modules/*/userapi/main.go",
		"modules/*/adminapi/main.go",
		"modules/*/openapi/main.go",
	}
	checked := 0
	for _, p := range patterns {
		files, err := filepath.Glob(filepath.Join(root, p))
		if err != nil {
			t.Fatalf("glob %s: %v", p, err)
		}
		for _, f := range files {
			checked++
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatalf("read %s: %v", f, err)
			}
			// 逐行扫非注释行（注释提及 router.Use 合法——
			// 代码行照抓，守护精度提升不降强度）
			for _, line := range strings.Split(string(src), "\n") {
				trimmed := strings.TrimSpace(line)
				if trimmed == "" || strings.HasPrefix(trimmed, "//") {
					continue
				}
				if strings.Contains(line, "router.Use(") {
					t.Errorf("面壳 %s 非注释行含 router.Use（面级件归端口装配，面壳禁挂）:\n%s", f, line)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("守护空转：未扫描到任何面壳文件（glob 模式失效？）")
	}
}

// checkSharedNoModuleImport 实现 R10：shared/* 零模块 import。
// shared 是 modules 之下的横切层（依赖方向 装配→modules→shared→internal），
// 模块的任何包——含 facade 根包与 modules 清单包——都不得被 shared 反向引用
// （这是与 R2 的关键差异：R2 的 facade 豁免只适用于模块间，对横切层不成立）。
// 返回违规描述列表。
func checkSharedNoModuleImport(deps map[string][]string) []string {
	var violations []string
	for pkg, ds := range deps {
		if !strings.HasPrefix(pkg, "server-api/shared/") {
			continue
		}
		for _, d := range ds {
			// 前缀不带尾斜杠：同时覆盖 modules 清单包本身与 modules/<m>/** 子树
			if strings.HasPrefix(d, "server-api/modules") {
				violations = append(violations,
					fmt.Sprintf("shared 包 %s 依赖了模块 %s（shared/* 零模块 import，横切层不得反向依赖领域模块）", pkg, d))
			}
		}
	}
	return violations
}

// TestSharedNoModuleImport 守护 R10：shared/* 禁止 import 任何模块。
func TestSharedNoModuleImport(t *testing.T) {
	if vs := checkSharedNoModuleImport(loadDeps(t)); len(vs) > 0 {
		for _, v := range vs {
			t.Error(v)
		}
	}
}

// checkTesthelperNotImportedByProduction 实现 R11：testhelper 是测试基建
// （setup/夹具/守护工具），只允许测试代码（_test.go）import——loadDeps 的
// import 图不含测试文件的 import，图里出现该包（含其子包）即生产源码在
// 消费测试基建。返回违规描述列表。
func checkTesthelperNotImportedByProduction(deps map[string][]string) []string {
	var violations []string
	isTesthelper := func(p string) bool {
		return p == "server-api/testhelper" || strings.HasPrefix(p, "server-api/testhelper/")
	}
	for pkg, ds := range deps {
		for _, d := range ds {
			if isTesthelper(d) {
				violations = append(violations, fmt.Sprintf(
					"生产包 %s import 了 testhelper（测试基建只限测试代码使用）", pkg))
			}
		}
	}
	return violations
}

// TestTesthelperNotImportedByProduction 守护 R11：testhelper 禁止被生产代码 import。
func TestTesthelperNotImportedByProduction(t *testing.T) {
	if vs := checkTesthelperNotImportedByProduction(loadDeps(t)); len(vs) > 0 {
		for _, v := range vs {
			t.Error(v)
		}
	}
}

// SECTION: 合成图单测（R11）

// 钉死「非测试 import 即违规、含子包、无豁免」，防守护空转回退。

func TestCheckTesthelperNotImportedByProductionSynthetic(t *testing.T) {
	cases := []struct {
		name string
		deps map[string][]string
		want int
	}{
		{
			name: "生产包 import testhelper 即违规（核心红线）",
			deps: map[string][]string{
				"server-api/internal/bootstrap": {"server-api/testhelper"},
			},
			want: 1,
		},
		{
			name: "生产包 import testhelper 子包同样违规",
			deps: map[string][]string{
				"server-api/internal/bootstrap": {"server-api/testhelper/spawn"},
			},
			want: 1,
		},
		{
			name: "路径仅前缀同串不违规（防误报）",
			deps: map[string][]string{
				"server-api/internal/bootstrap": {"server-api/testhelperx"},
			},
			want: 0,
		},
		{
			name: "testhelper 自身依赖平台包合法（红线只管消费方向）",
			deps: map[string][]string{
				"server-api/testhelper": {"server-api/internal/global"},
			},
			want: 0,
		},
		{
			name: "生产包依赖无关包不参与",
			deps: map[string][]string{
				"server-api/internal/bootstrap": {"server-api/internal/config"},
			},
			want: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if vs := checkTesthelperNotImportedByProduction(tc.deps); len(vs) != tc.want {
				t.Fatalf("违规数 = %d, want = %d：%v", len(vs), tc.want, vs)
			}
		})
	}
}

// —— 合成图单测（R10）：钉死「横切层全禁模块、无 facade 豁免」与参与边界，
// 防守护空转回退或误把 R2 的 facade 豁免套到 shared。——

func TestCheckSharedNoModuleImportSynthetic(t *testing.T) {
	cases := []struct {
		name string
		deps map[string][]string
		want int
	}{
		{
			name: "shared 子包依赖模块内部包即违规（核心红线）",
			deps: map[string][]string{
				"server-api/shared/lang": {"server-api/modules/account/internal/service/auth"},
			},
			want: 1,
		},
		{
			name: "shared 依赖模块 facade 根包同样违规（无 facade 豁免，区别于 R2）",
			deps: map[string][]string{
				"server-api/shared/audit": {"server-api/modules/account"},
			},
			want: 1,
		},
		{
			name: "shared 依赖 modules 清单包本身同样违规",
			deps: map[string][]string{
				"server-api/shared/health": {"server-api/modules"},
			},
			want: 1,
		},
		{
			name: "非 shared 包依赖模块不归本守护管（R1/R2 各自的辖区）",
			deps: map[string][]string{
				"server-api/internal/registry": {"server-api/modules/example"},
			},
			want: 0,
		},
		{
			name: "shared 依赖 shared 兄弟包与平台 internal 包合法（依赖正向）",
			deps: map[string][]string{
				"server-api/shared/audit": {
					"server-api/shared/ecode",
					"server-api/internal/config",
				},
			},
			want: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if vs := checkSharedNoModuleImport(tc.deps); len(vs) != tc.want {
				t.Fatalf("违规数 = %d, want = %d：%v", len(vs), tc.want, vs)
			}
		})
	}
}

// SECTION: R9 能力包禁直接依赖 gorm（源码文本扫描，同 R6-R8 机制）

// service 层只见领域语义与编排，DB 操作全部落 DAO（复杂事务下沉 DAO 方法，
// 规则见 .claude/rules/service-standard.md）；此前仅约定句、无守护。落位标记：
// modules/*/internal/service/ 非测试 .go 含 `gorm.io/gorm` import 即违规——
// *gorm.DB / global.Database() 链式用法必经该 import，import 即精确标记。
// _test.go 不参与（测试夹具可建库）。

// checkServiceNoGorm 实现 R9：返回违规描述列表。
func checkServiceNoGorm(root string) []string {
	var violations []string
	modDir := filepath.Join(root, "modules")
	walkErr := filepath.WalkDir(modDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, relErr := filepath.Rel(modDir, path)
		if relErr != nil || !strings.Contains(filepath.ToSlash(rel), "/internal/service/") {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			violations = append(violations, fmt.Sprintf("读 %s 失败: %v", rel, readErr))
			return nil
		}
		if strings.Contains(string(data), "gorm.io/gorm") {
			violations = append(violations, fmt.Sprintf("能力包源码直接依赖 gorm（分层契约：DB 操作落 DAO）: %s", rel))
		}
		return nil
	})
	if walkErr != nil {
		violations = append(violations, fmt.Sprintf("扫描 service 树失败: %v", walkErr))
	}
	return violations
}

// TestServiceNoGorm 真实仓树 R9：service 树零 gorm 直接依赖。
func TestServiceNoGorm(t *testing.T) {
	root := projectRoot(t)
	if vs := checkServiceNoGorm(root); len(vs) != 0 {
		t.Fatalf("service 树存在 gorm 直接依赖：%v", vs)
	}
}

func TestCheckServiceNoGormSynthetic(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  int
	}{
		{
			name: "service 能力包 import gorm 违规",
			files: map[string]string{
				"modules/example/internal/service/admin/order/service.go": "package order\n\nimport \"gorm.io/gorm\"\n\nvar _ *gorm.DB\n",
			},
			want: 1,
		},
		{
			name: "dao 层同串不违规（dao 本就是 gorm 消费层）",
			files: map[string]string{
				"modules/example/internal/dao/order.go": "package dao\n\nimport \"gorm.io/gorm\"\n\nvar _ *gorm.DB\n",
			},
			want: 0,
		},
		{
			name: "测试文件豁免（夹具可建库）",
			files: map[string]string{
				"modules/example/internal/service/admin/order/service_test.go": "package order\n\nimport \"gorm.io/gorm\"\n\nvar _ *gorm.DB\n",
			},
			want: 0,
		},
		{
			name: "面侧目录不含 internal/service 段不违规",
			files: map[string]string{
				"modules/example/adminapi/order/router.go": "package order\n\nimport \"gorm.io/gorm\"\n\nvar _ *gorm.DB\n",
			},
			want: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for path, content := range tc.files {
				full := filepath.Join(root, path)
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					t.Fatalf("建目录失败: %v", err)
				}
				if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
					t.Fatalf("写文件失败: %v", err)
				}
			}
			if vs := checkServiceNoGorm(root); len(vs) != tc.want {
				t.Fatalf("违规数 = %d, want = %d：%v", len(vs), tc.want, vs)
			}
		})
	}
}
