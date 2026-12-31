// 注入预算守护：.claude/rules 的场景注入行数红线、frontmatter 严格校验与仓外软链检查。
// 门控见 ruleGate——默认仅模板维护仓执行（git remote 判据），clone 跳过。

package archtest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"server-api/testhelper"
)

const rulesGuardEnv = "RULES_BUDGET_GUARD"

// 规则条目行：仅接受「两空格缩进 + - + 可选引号包裹的 / 开头路径」的规范形态。
var ruleEntryRe = regexp.MustCompile(`^  - "?(/[^"]+)"?$`)

// gateRepoRe 模板维护仓正主判据：GitHub 上 gomooth/quick-server-template 的
// SSH/HTTPS 形态。fork（后缀变形）与他 forge 镜像（GitLab/cnb 等）不命中——
// 镜像 CI 检出用 RULES_BUDGET_GUARD=1 强制开（spec 既定逃生口）。
var gateRepoRe = regexp.MustCompile(`github\.com[:/]gomooth/quick-server-template(\.git)?$`)

// gateURLMatches 判断 git remote URL 是否指向模板维护仓。
func gateURLMatches(url string) bool {
	return gateRepoRe.MatchString(strings.ToLower(url))
}

// gateEnvDecision 解析门控 env 取值：显式开 / 显式关 / 未设置回落默认 / 非法值。
// 非法值 fail-loud——守护最忌静默失效（CI 里 env typo 不能让守护悄悄不跑）。
func gateEnvDecision(v string) (on, off, invalid bool) {
	switch v {
	case "1":
		return true, false, false
	case "0":
		return false, true, false
	case "":
		return false, false, false
	default:
		return false, false, true
	}
}

// ruleGate 守护执行门控：env 强制开/关优先；默认按 git remote 判本仓，
// clone（无 remote / 他仓 / git 不可用）跳过——模板红线对克隆者是误报。
func ruleGate(t *testing.T) {
	t.Helper()
	on, off, invalid := gateEnvDecision(os.Getenv(rulesGuardEnv))
	switch {
	case on:
		return
	case off:
		t.Skip("模板维护守护被 RULES_BUDGET_GUARD=0 显式关闭")
	case invalid:
		t.Fatalf("%s 取值非法（只认 1 / 0 / 未设置）：%q", rulesGuardEnv, os.Getenv(rulesGuardEnv))
	}
	cmd := exec.Command("git", "remote", "get-url", "origin")
	cmd.Dir = rulesRoot(t)
	out, err := cmd.Output()
	if err != nil {
		t.Skipf("模板维护守护：无法读取 git remote（%v）——clone 跳过，强制开用 %s=1", err, rulesGuardEnv)
	}
	if !gateURLMatches(strings.TrimSpace(string(out))) {
		t.Skip("模板维护守护：非模板仓（clone）跳过，强制开用 RULES_BUDGET_GUARD=1")
	}
}

func rulesRoot(t *testing.T) string {
	t.Helper()
	root, err := testhelper.FindProjectRoot()
	if err != nil {
		t.Fatalf("find project root failed: %v", err)
	}
	return root
}

// parseRuleFrontmatter 严格解析规则文件头：仅接受「paths: + 缩进列表」的规范形态。
// Claude Code 只读 paths，frontmatter 解析失败时规则会静默变成无条件常驻——
// 这里把一切偏离规范形态的输入判错：宁可误报逼规范，不可漏报放常驻。
func parseRuleFrontmatter(content string) (paths []string, body string, err error) {
	lines := strings.Split(content, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return nil, "", fmt.Errorf("frontmatter 缺起始 ---")
	}
	if len(lines) < 2 || strings.TrimSpace(lines[1]) != "paths:" {
		return nil, "", fmt.Errorf("第二行须为 paths:")
	}
	for i := 2; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			return paths, strings.Join(lines[i+1:], "\n"), nil
		}
		m := ruleEntryRe.FindStringSubmatch(lines[i])
		if m == nil {
			return nil, "", fmt.Errorf("第 %d 行非规范条目（须形如 `  - \"<path>\"`）：%q", i+1, lines[i])
		}
		paths = append(paths, m[1])
	}
	return nil, "", fmt.Errorf("frontmatter 缺闭合 ---")
}

// matchRulePath 规则 glob 匹配：`/` 锚定仓库根、`**` 匹配零或多层目录、`*` 单段。
// 语义与 Claude Code 规则路径一致（`*` 尾不进子目录、`/` 开头锚根）。
func matchRulePath(pattern, path string) bool {
	segs := strings.Split(strings.TrimPrefix(pattern, "/"), "/")
	var re strings.Builder
	re.WriteString("^")
	for i, s := range segs {
		last := i == len(segs)-1
		if s == "**" {
			if last {
				re.WriteString(`(?:[^/]+/)*[^/]+`) // 尾部 **：一或多层
			} else {
				re.WriteString(`(?:[^/]+/)*`) // 中段 **：零或多层目录
				continue                      // 不补 "/"，由 ** 段吸收
			}
		} else {
			re.WriteString(strings.ReplaceAll(regexp.QuoteMeta(s), `\*`, `[^/]+`))
		}
		if !last {
			re.WriteString("/")
		}
	}
	re.WriteString("$")
	matched, _ := regexp.MatchString(re.String(), path)
	return matched
}

type ruleFile struct {
	Name  string
	Paths []string
	Lines int // 与 wc -l 同口径（换行符计数）
}

// loadRules 读取 .claude/rules/*.md（仅一层），frontmatter 非规范即失败。
func loadRules(t *testing.T) []ruleFile {
	t.Helper()
	dir := filepath.Join(rulesRoot(t), ".claude", "rules")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read rules dir failed: %v", err)
	}
	var rules []ruleFile
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatalf("read rule %s failed: %v", e.Name(), err)
		}
		paths, _, err := parseRuleFrontmatter(string(raw))
		if err != nil {
			t.Fatalf("规则 %s frontmatter 非规范：%v", e.Name(), err)
		}
		if len(paths) == 0 {
			t.Fatalf("规则 %s paths 为空", e.Name())
		}
		rules = append(rules, ruleFile{
			Name:  e.Name(),
			Paths: paths,
			Lines: strings.Count(string(raw), "\n"),
		})
	}
	sort.Slice(rules, func(i, j int) bool { return rules[i].Name < rules[j].Name })
	return rules
}

func TestRulesGateURLMatch(t *testing.T) {
	cases := []struct {
		url  string
		want bool
	}{
		{"https://github.com/gomooth/quick-server-template.git", true},
		{"git@github.com:gomooth/quick-server-template.git", true},
		{"https://github.com/royee/myapp.git", false},
		{"", false},
		{"https://gitlab.com/x/quick-server-template.git", false},
		{"https://github.com/gomooth/quick-server-template-fork.git", false},
		{"https://gitlab.com/g/gomooth/quick-server-template", false},
		{"https://gitlab.com/gomooth/quick-server-template.git", false},
	}
	for _, c := range cases {
		if got := gateURLMatches(c.url); got != c.want {
			t.Errorf("gateURLMatches(%q) = %v, want %v", c.url, got, c.want)
		}
	}
}

func TestRulesGateEnvDecision(t *testing.T) {
	cases := []struct {
		env     string
		on      bool
		off     bool
		invalid bool
	}{
		{"1", true, false, false},
		{"0", false, true, false},
		{"", false, false, false},
		{"true", false, false, true},
		{"yes", false, false, true},
		{"2", false, false, true},
	}
	for _, c := range cases {
		on, off, invalid := gateEnvDecision(c.env)
		if on != c.on || off != c.off || invalid != c.invalid {
			t.Errorf("gateEnvDecision(%q) = (on=%v, off=%v, invalid=%v), want (on=%v, off=%v, invalid=%v)",
				c.env, on, off, invalid, c.on, c.off, c.invalid)
		}
	}
}

func TestRulesPathMatch(t *testing.T) {
	cases := []struct {
		pattern string
		path    string
		want    bool
	}{
		{"/modules/*/internal/service/**", "modules/account/internal/service/user/auth/service.go", true},
		{"/modules/*/internal/cache/*", "modules/account/internal/cache/open_app.go", true},
		{"/modules/*/internal/cache/*", "modules/account/internal/cache/sub/x.go", false},
		{"/internal/server/*port/**", "internal/server/openapiport/middleware.go", true},
		{"/internal/server/*port/**", "internal/server/crontab/x.go", false},
		{"/**/*_test.go", "modules/account/f.go_test.go", true},
		{"/**/*_test.go", "modules/account/f.go", false},
		{"/modules/**", "modules/account/facade.go", true},
		{"/modules/**", "modules/f.go", true},
		{"/a/**/b.go", "a/b.go", true},
	}
	for _, c := range cases {
		if got := matchRulePath(c.pattern, c.path); got != c.want {
			t.Errorf("matchRulePath(%q, %q) = %v, want %v", c.pattern, c.path, got, c.want)
		}
	}
}

func TestRulesParseFrontmatter(t *testing.T) {
	paths, body, err := parseRuleFrontmatter("---\npaths:\n  - \"/a/**\"\n  - \"/b/*\"\n---\nbody\n")
	if err != nil {
		t.Fatalf("规范形态解析失败: %v", err)
	}
	if len(paths) != 2 || paths[0] != "/a/**" || paths[1] != "/b/*" {
		t.Errorf("paths = %v, want [/a/** /b/*]", paths)
	}
	if body != "body\n" {
		t.Errorf("body = %q, want %q", body, "body\n")
	}

	bad := []struct {
		name    string
		content string
	}{
		{"缺闭合", "---\npaths:\n  - \"/a\"\n"},
		{"paths 非列表", "---\npaths: \"/a\"\n---\nx\n"},
		{"空条目", "---\npaths:\n  - \"\"\n---\nx\n"},
		{"其他键", "---\ndescription: x\n---\nx\n"},
		{"缺起始", "paths:\n  - \"/a\"\n---\nx\n"},
	}
	for _, c := range bad {
		if _, _, err := parseRuleFrontmatter(c.content); err == nil {
			t.Errorf("%s：应判错却通过", c.name)
		}
	}
}

func TestRulesFrontmatterValid(t *testing.T) {
	ruleGate(t)
	rules := loadRules(t)
	if len(rules) < 1 {
		t.Fatal("rules 目录为空")
	}
}

func TestRulesNoExternalSymlink(t *testing.T) {
	ruleGate(t)
	root := rulesRoot(t)
	dir := filepath.Join(root, ".claude", "rules")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read rules dir failed: %v", err)
	}
	for _, e := range entries {
		if e.Type()&os.ModeSymlink == 0 {
			continue
		}
		target, err := filepath.EvalSymlinks(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Errorf("规则 %s 软链无法解析（paths 规则会静默不加载）：%v", e.Name(), err)
			continue
		}
		rel, err := filepath.Rel(root, target)
		if err != nil || strings.HasPrefix(rel, "..") {
			t.Errorf("规则 %s 软链指向仓外 %s（paths 规则不加载）", e.Name(), target)
		}
	}
}

func TestRulesScenarioBudget(t *testing.T) {
	ruleGate(t)
	rules := loadRules(t)
	scenarios := []struct {
		name  string
		files []string
		red   int
	}{
		// 红线=当前实测值（wc 口径；log-standard.md 精简后 2026-12-05 重校）
		{"floor-modules", []string{"modules/account/facade.go"}, 122},
		{"service", []string{"modules/account/internal/service/user/auth/service.go"}, 258}, // tygo.md 补第四条 attr 映射后 2026-12-21 重校
		{"userapi", []string{"modules/account/userapi/auth/controller.go"}, 304},
		{"adminapi", []string{"modules/account/adminapi/file/controller.go"}, 304},
		{"openapi-face", []string{"modules/account/openapi/signatures/controller.go"}, 222},
		{"module-middleware", []string{"modules/account/internal/middleware/login_rate_limit.go"}, 143},
		{"module-middleware-openapi", []string{"modules/account/internal/middleware/openapi/auth.go"}, 163},
		{"httpserver", []string{"internal/httpserver/mount.go"}, 79},
		{"registry", []string{"internal/registry/registry.go"}, 112}, // 加入 versioned-migrations.md 后 2026-12-18 重校
		{"openapiport-mw", []string{"internal/server/openapiport/middleware.go"}, 99},
		{"dao", []string{"modules/account/internal/dao/user.go"}, 322},
		{"model", []string{"modules/account/internal/model/user.go"}, 322},
		{"cache", []string{"modules/account/internal/cache/open_app.go"}, 211},
		{"module-go", []string{"modules/example/module.go"}, 281},
		{"core", []string{"modules/example/internal/core/producer.go"}, 281},
		{"consumer", []string{"modules/example/consumer/test.go"}, 225},
		{"ecode-module", []string{"modules/account/internal/ecode/ecode.go"}, 285}, // tygo.md 补第四条 attr 映射后 2026-12-21 重校
		{"langs-module", []string{"modules/account/langs/zh-CN.json"}, 149},
		{"ecode-shared", []string{"shared/ecode/error_code.go"}, 149},
		{"langs-shared", []string{"shared/lang/langs/zh-CN.json"}, 149},
		{"dao-test", []string{"modules/account/internal/dao/user_test.go"}, 451}, // 运行测试节补 make gate 行与 CI 轻档口径后 2026-12-23 重校
	}
	for _, sc := range scenarios {
		total := 0
		var detail []string
		for _, f := range sc.files {
			if _, err := os.Stat(filepath.Join(rulesRoot(t), f)); err != nil {
				t.Errorf("场景 %s 代表文件不存在（场景漂移，须同步更新场景表）：%s", sc.name, f)
				continue
			}
			for _, r := range rules {
				for _, p := range r.Paths {
					if matchRulePath(p, f) {
						total += r.Lines
						detail = append(detail, fmt.Sprintf("%s(%d)", r.Name, r.Lines))
						break
					}
				}
			}
		}
		if total > sc.red {
			t.Errorf("场景 %s 注入预算 %d 行超红线 %d（命中：%s；clone 误触发可设 RULES_BUDGET_GUARD=0 关闭）",
				sc.name, total, sc.red, strings.Join(detail, " + "))
		}
	}
}
