package modules

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/internal/registry"
)

// TestRegisterAllWiresRegistry 装配清单登记态完整性（市场仓形态：模板
// 出厂模块 + rbac 成品模块——清单内每个模块的面/任务/命令/消费者经
// RegisterAll 落进 registry；探针组与平台命令在 cmd/server/main.go
// 装配层另行登记，由子进程端到端实证）。
// 断言取精确值：新增/删除模块导致登记面数变化时，本守护红——清单变化
// 须过目（mooth 重生成清单后同步更新此断言即维护动作）。
func TestRegisterAllWiresRegistry(t *testing.T) {
	t.Cleanup(func() {
		registry.ResetForTest()
		global.ResetForTest()
	})

	RegisterAll()

	assert.Len(t, registry.Routes(registry.PortUser), 1, "用户端端口模块面登记数（account userapi）")
	assert.Len(t, registry.Routes(registry.PortAdmin), 5, "管理端端口模块面登记数（account adminapi + audit 门控 + system adminapi + example adminapi + rbac adminapi）")
	assert.Len(t, registry.Routes(registry.PortOpenAPI), 2, "开放面端口模块面登记数（account openapi + system openapi）")

	// 任务/命令/消费者（example 模块全形态登记 + shared 平台命令 + rbac 自举命令）
	assert.NotEmpty(t, registry.Jobs(), "任务登记应为非空（example.simple）")
	if _, ok := registry.CommandByName("example-simple"); !ok {
		t.Error("模块命令 example-simple 应已登记")
	}
	if _, ok := registry.CommandByName("rbac:sync-permissions"); !ok {
		t.Error("模块命令 rbac:sync-permissions 应已登记（rbac 路由权限点同步）")
	}
	if _, ok := registry.CommandByName("lang:reload"); !ok {
		t.Error("平台命令 lang:reload 应已登记（sharedlang.RegisterCommands）")
	}
	assert.NotEmpty(t, registry.Consumers(), "消费者登记应为非空（example redis）")

	// 启动钩子（account 管理员种子）
	require.NotEmpty(t, registry.BootHooks(), "启动钩子应为非空（account 管理员种子）")
}

// marketIndexPath 目录索引读取路径（新旧布局双兼容）：优先 `.mooth/index.toml`
// （新布局，市场自有文件收拢于 .mooth/）；缺失则回落仓根 `.mooth-index.toml`
// （旧布局，由下一次 `mooth sync-market` 迁入 `.mooth/`）。仅路径解析双轨，
// 对拍断言口径不变：索引与树任一侧漂移在两种布局下都即红。
func marketIndexPath() string {
	const newLayoutPath = "../.mooth/index.toml"
	if _, err := os.Stat(newLayoutPath); err == nil {
		return newLayoutPath
	}
	return "../.mooth-index.toml"
}

// TestMarketIndexMatchesTree 目录索引对拍哨兵：.mooth/index.toml（新布局，
// 旧布局回落仓根 .mooth-index.toml）的条目名集合与 modules/ 目录集合
// 全等——索引与树任一侧漂移即红
// （树有目录而索引无条目=漏登记；索引有条目而树无目录=索引幻觉；
// 新增/删除模块须同步索引，与 mooth list-modules 的对拍口径一致）。
func TestMarketIndexMatchesTree(t *testing.T) {
	var idx struct {
		Module []struct {
			Name         string `toml:"name"`
			Description  string `toml:"description"`
			EcodeSegment string `toml:"ecode_segment"`
			Factory      bool   `toml:"factory"`
		} `toml:"module"`
	}
	data, err := os.ReadFile(marketIndexPath())
	require.NoError(t, err, "读目录索引失败（.mooth/index.toml 或仓根 .mooth-index.toml 须存在）")
	md, err := toml.Decode(string(data), &idx)
	require.NoError(t, err, "目录索引解析失败")
	require.Empty(t, md.Undecoded(), "目录索引含未知键（严格解析防拼写漂移）")

	indexed := map[string]bool{}
	for _, m := range idx.Module {
		indexed[m.Name] = true
	}

	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	treeDirs := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() {
			treeDirs[e.Name()] = true
		}
	}

	for name := range treeDirs {
		if !indexed[name] {
			t.Errorf("modules/%s 目录未登记进目录索引（漏登记——补 [[module]] 条目）", name)
		}
	}
	for name := range indexed {
		if !treeDirs[name] {
			t.Errorf("索引条目 %s 无对应 modules/ 目录（索引幻觉——修正条目或恢复目录）", name)
		}
	}
	assert.Equal(t, len(treeDirs), len(idx.Module), "索引条目数与模块目录数应全等")
}

// versionPattern 合法模块版本：主.次.修订（可选 -预发布），不带 v 前缀
// （语义化版本子集，与 mooth release-module 写入 .mooth-module.toml
// version 键的取值口径一致；两仓独立，本仓自持判定）。
var versionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$`)

var changelogHeadingPattern = regexp.MustCompile(`^## (未发布|\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?（\d{4}-\d{2}-\d{2}）)$`)

// moduleTagPattern 模块 tag 形如 <name>/vX.Y.Z[-pre]（模块独立版本 tag，附注 tag）。
var moduleTagPattern = regexp.MustCompile(`^(\S+)/v(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)$`)

// declaredVersion 读模块声明 .mooth-module.toml 的 version 键（缺失=空）。
func declaredVersion(t *testing.T, dir string) string {
	t.Helper()
	var decl struct {
		Version string `toml:"version"`
	}
	data, err := os.ReadFile(dir + "/.mooth-module.toml")
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatalf("读模块声明失败: %v", err)
	}
	if _, err := toml.Decode(string(data), &decl); err != nil {
		t.Fatalf("模块声明解析失败（%s）: %v", dir, err)
	}
	return decl.Version
}

// declaredVersionAt 读指定 git 仓（repoDir，可为临时合成仓）中指定提交
// 处模块声明 .mooth-module.toml 的 version 键。**路径必须仓根相对**——
// git show 的 path 不吃工作目录相对路径，须带 modules/ 前缀（漏前缀读
// 不到文件，曾致 tag 对拍整段失效）。
func declaredVersionAt(t *testing.T, repoDir, ref, name string) string {
	t.Helper()
	rel := "modules/" + name + "/.mooth-module.toml"
	cmd := exec.Command("git", "show", ref+":"+rel)
	cmd.Dir = repoDir
	data, err := cmd.Output()
	if err != nil {
		t.Fatalf("git show %s:%s 失败: %v", ref, rel, err)
	}
	var decl struct {
		Version string `toml:"version"`
	}
	if _, err := toml.Decode(string(data), &decl); err != nil {
		t.Fatalf("模块声明解析失败（modules/%s@%s）: %v", name, ref, err)
	}
	return decl.Version
}

// headDeclaredVersion 读仓内（repoDir 文件系统路径）HEAD 处模块声明的
// version 键（缺失=空）。
func headDeclaredVersion(t *testing.T, repoDir, name string) string {
	t.Helper()
	return declaredVersion(t, filepath.Join(repoDir, "modules", name))
}

// tagDeclarationIssues 模块 tag 与声明一致性检查核心：返回问题清单
// （空=通过）。tag 处声明==tag 版本；HEAD 处声明==最新正式版（预发布
// 不计）。抽函数便于合成仓用例直接执行（真实仓首 tag 发布前哨兵 Skip，
// 盲区由合成仓用例关死）。
func tagDeclarationIssues(t *testing.T, repoDir string) []string {
	t.Helper()
	var issues []string
	tagCmd := exec.Command("git", "tag", "-l", "*/v*")
	tagCmd.Dir = repoDir
	tagOut, err := tagCmd.Output()
	if err != nil {
		t.Fatalf("git tag -l 失败: %v", err)
	}
	// 模块名 → 该模块最新正式版（去预发布）
	latest := map[string]string{}
	for _, tag := range strings.Fields(string(tagOut)) {
		mm := moduleTagPattern.FindStringSubmatch(tag)
		if mm == nil {
			continue
		}
		name, ver := mm[1], mm[2]
		if declaredVersionAt(t, repoDir, tag, name) != ver {
			issues = append(issues, fmt.Sprintf("模块 %s tag %s 处声明版本应等于 tag 版本 %s", name, tag, ver))
		}
		if strings.Contains(ver, "-") {
			continue // 预发布不计入最新正式版
		}
		if compareVersion(ver, latest[name]) > 0 {
			latest[name] = ver
		}
	}
	names := make([]string, 0, len(latest))
	for name := range latest {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if headVer := headDeclaredVersion(t, repoDir, name); headVer != latest[name] {
			issues = append(issues, fmt.Sprintf("模块 %s HEAD 处声明 version=%q 应等于最新正式版 %s（由 mooth release-module 维护）", name, headVer, latest[name]))
		}
	}
	return issues
}

// changelogHeadings 读模块 CHANGELOG.md（文件系统路径，模块目录相对包
// 目录）的全部二级标题。
func changelogHeadings(t *testing.T, moduleDir string) []string {
	t.Helper()
	data, err := os.ReadFile(moduleDir + "/CHANGELOG.md")
	if err != nil {
		t.Fatalf("读 %s/CHANGELOG.md 失败: %v", moduleDir, err)
	}
	var headings []string
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "## ") {
			headings = append(headings, strings.TrimRight(line, "\r"))
		}
	}
	return headings
}

// TestModuleDeclarationsAndChangelogs 成品件声明与变更记录哨兵：索引里
// factory=false 的每个模块——.mooth-module.toml 的 version 要么缺省
// （未发布）要么是合法版本；模块根有 CHANGELOG.md 且每个二级标题形如
// 「## 未发布」或「## <合法版本>（YYYY-MM-DD）」（模块版本 = 本仓模块
// tag，声明由 mooth release-module 写入，变更记录随模块分发）。
func TestModuleDeclarationsAndChangelogs(t *testing.T) {
	var idx struct {
		Module []struct {
			Name         string `toml:"name"`
			Description  string `toml:"description"`
			EcodeSegment string `toml:"ecode_segment"`
			Factory      bool   `toml:"factory"`
		} `toml:"module"`
	}
	data, err := os.ReadFile(marketIndexPath())
	require.NoError(t, err, "读目录索引失败（.mooth/index.toml 或仓根 .mooth-index.toml 须存在）")
	md, err := toml.Decode(string(data), &idx)
	require.NoError(t, err, "目录索引解析失败")
	require.Empty(t, md.Undecoded(), "目录索引含未知键（严格解析防拼写漂移）")

	for _, m := range idx.Module {
		if m.Factory {
			continue
		}
		dir := m.Name
		if v := declaredVersion(t, dir); v != "" && !versionPattern.MatchString(v) {
			t.Errorf("模块 %s 声明 version=%q 非合法版本（主.次.修订，不带 v；由 mooth release-module 写入）", m.Name, v)
		}
		headings := changelogHeadings(t, dir)
		require.NotEmpty(t, headings, "模块 %s 的 CHANGELOG.md 应存在且含二级标题节", m.Name)
		for _, h := range headings {
			if !changelogHeadingPattern.MatchString(h) {
				t.Errorf("模块 %s CHANGELOG.md 标题 %q 不合法（应为「## 未发布」或「## <合法版本>（YYYY-MM-DD）」）", m.Name, h)
			}
		}
	}
}

// compareVersion 语义化版本数值比较（-1/0/1）：主/次/修订三段逐段比
// 整数。**不能字典序**——字符串比较下 "1.10.0" < "1.9.0"，次版本滚动到
// 两位时「最新正式版」选取会停在旧版，哨兵将假红或掩盖真漂移。预发布
// 规则取最小必要形态：三段相等时无预发布后缀者更新（预发布 < 正式发
// 布）；双方均带预发布按后缀字典序（本哨兵场景够用，不实现完整 semver
// 预发布比较）。空串视为最小（尚无正式版）。
func compareVersion(a, b string) int {
	seg := func(v string) ([3]int, string) {
		var out [3]int
		core, pre := v, ""
		if i := strings.IndexByte(v, '-'); i >= 0 {
			core, pre = v[:i], v[i+1:]
		}
		for i, p := range strings.SplitN(core, ".", 3) {
			out[i], _ = strconv.Atoi(p)
		}
		return out, pre
	}
	pa, prea := seg(a)
	pb, preb := seg(b)
	for i := range pa {
		switch {
		case pa[i] < pb[i]:
			return -1
		case pa[i] > pb[i]:
			return 1
		}
	}
	switch {
	case prea == "" && preb != "":
		return 1 // 正式发布 > 预发布
	case prea != "" && preb == "":
		return -1
	default:
		return strings.Compare(prea, preb)
	}
}

// TestCompareVersion compareVersion 纯函数单测（不依赖 git tag）：字典序
// 反例（1.10.0 vs 1.9.0）、预发布剥除（1.0.0-beta.1 < 1.0.0）、相等。
func TestCompareVersion(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.9.0", "1.10.0", -1}, // 字典序会误判 1.10.0 < 1.9.0，必须数值逐段
		{"1.10.0", "1.9.0", 1},
		{"1.0.0-beta.1", "1.0.0", -1}, // 预发布后缀剥除后同段比较
		{"1.0.0", "1.0.0-beta.1", 1},
		{"2.3.4", "2.3.4", 0},
		{"1.2.3", "1.2.10", -1}, // 修订段两位数
		{"", "0.0.1", -1},       // 空串（尚无正式版）为最小
		{"0.0.1", "", 1},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, compareVersion(c.a, c.b), "compareVersion(%q, %q)", c.a, c.b)
	}
}

// TestModuleTagsMatchDeclarations 模块 tag 与声明一致性哨兵：每个模块
// tag（<name>/v*）指向的提交处，声明的 version 等于 tag 版本；HEAD 处
// 声明的 version 等于该模块最新正式版（无正式版时为空）。浅克隆或尚无
// 模块 tag 时 Skip（首个模块 tag 发布后本哨兵自动生效）。
func TestModuleTagsMatchDeclarations(t *testing.T) {
	cmd := exec.Command("git", "rev-parse", "--is-shallow-repository")
	out, err := cmd.Output()
	require.NoError(t, err, "git rev-parse --is-shallow-repository 失败")
	if strings.TrimSpace(string(out)) == "true" {
		t.Skip("浅克隆无完整 tag 历史，跳过模块 tag 对拍")
	}

	tagOut, err := exec.Command("git", "tag", "-l", "*/v*").Output()
	require.NoError(t, err, "git tag -l 失败")
	if len(strings.Fields(string(tagOut))) == 0 {
		t.Skip("仓内尚无模块 tag（<name>/v*），跳过对拍（首个模块发布后本哨兵生效）")
	}

	for _, issue := range tagDeclarationIssues(t, "..") {
		t.Error(issue)
	}
}

// initTaggedModuleRepo 合成最小市场仓（临时目录）：modules/rbac/ 声明
// tagDeclVer 的提交打附注 tag rbac/v<tagVer>（tag 名带 v 前缀，与真实
// 模块 tag 形态一致），随后 HEAD 处声明改为 headVer。供哨兵核心路径在
// 首 tag 发布前真实执行（Skip 盲区关死）。
func initTaggedModuleRepo(t *testing.T, tagVer, tagDeclVer, headVer string) string {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Stderr = os.Stderr
		require.NoError(t, cmd.Run(), "git %v 失败", args)
	}
	git("init", "-q")
	git("config", "user.email", "test@example.com")
	git("config", "user.name", "test")
	writeDecl := func(v string) {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "modules", "rbac"), 0o755))
		require.NoError(t, os.WriteFile(
			filepath.Join(dir, "modules", "rbac", ".mooth-module.toml"),
			[]byte("name = \"rbac\"\nversion = \""+v+"\"\n"), 0o644))
	}
	writeDecl(tagDeclVer)
	git("add", "-A")
	git("commit", "-q", "-m", "init")
	git("tag", "-a", "rbac/v"+tagVer, "-m", "release")
	if headVer != tagVer {
		writeDecl(headVer)
		git("commit", "-q", "-am", "bump")
	}
	return dir
}

// TestTagDeclarationIssuesSynthetic 合成仓直接执行哨兵核心路径（真实仓
// 尚无模块 tag 时 TestModuleTagsMatchDeclarations Skip，本用例杜绝盲区）：
// 一致形态零问题；tag 处声明错版判红；HEAD 落后最新正式版判红。
func TestTagDeclarationIssuesSynthetic(t *testing.T) {
	t.Run("一致_零问题", func(t *testing.T) {
		dir := initTaggedModuleRepo(t, "0.1.0", "0.1.0", "0.1.0")
		require.Empty(t, tagDeclarationIssues(t, dir), "tag/HEAD 声明与版本全一致时不应有问题")
	})
	t.Run("tag处声明错版_判红", func(t *testing.T) {
		dir := initTaggedModuleRepo(t, "0.1.0", "0.0.9", "0.1.0")
		issues := tagDeclarationIssues(t, dir)
		require.Len(t, issues, 2, "tag 处声明 0.0.9 != tag 0.1.0，连带 HEAD(仍 0.0.9) != 最新正式版，应恰两条问题")
		assert.Contains(t, issues[0], "rbac/v0.1.0 处声明版本应等于 tag 版本 0.1.0")
	})
	t.Run("HEAD落后最新正式版_判红", func(t *testing.T) {
		dir := initTaggedModuleRepo(t, "0.2.0", "0.2.0", "0.1.0")
		issues := tagDeclarationIssues(t, dir)
		require.Len(t, issues, 1, "HEAD 声明 0.1.0 落后 tag 0.2.0 应恰一条问题")
		assert.Contains(t, issues[0], "最新正式版 0.2.0")
	})
}
