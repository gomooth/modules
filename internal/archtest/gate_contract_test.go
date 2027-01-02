// 统一门契约守护：Makefile 的 gate / fmt-check / fmt 三目标构成格式与门禁的唯一口径
// （CI gate、pre-push、mooth release-template 都经 make gate 同构消费；授权步经
// mooth 钉版 go run）。本守护锁定
// 契约形态：gate 首行锁 fmt-check → lint-full 顺序、test 缺省增量而 test-full 为闸门态
// （-count=1，读 git 索引的守护测试依赖它，缓存会回放旧结果）、lint 缺省增量而
// lint-full 为门禁、fmt 与 fmt-check 文件集同源（GO_FILES）、
// fmt-check 是纯检查门（goimports -l，不带写盘 -w）、gate 不复用开发态带缓存的
// test-short；CI gate job 的 script 锁恰两行（装 goimports + make gate）——格式检查
// 单点在 Makefile（反目标：CI 不得手写格式检查行）；pre-push 以可执行位入库。
package archtest

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/testhelper"
)

// targetRecipe 从 Makefile 文本截取指定目标的完整块（目标行 + recipe）：
// 以 (?m)^<name>: 定位，截到下一个顶层目标定义行（(?m)^[a-zA-Z][^\s=:]*:，
// 识别带先决条件的目标行；变量赋值行不含紧跟名字的冒号、不算目标）之前。
// 注意：截取范围含紧随其后的下一目标注释行——只判 recipe 时用 recipeLines 过滤。
func targetRecipe(t *testing.T, mf, name string) string {
	t.Helper()

	loc := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(name) + `:`).FindStringIndex(mf)
	require.NotNil(t, loc, "Makefile 缺少目标 %s:", name)

	next := regexp.MustCompile(`(?m)^[a-zA-Z][^\s=:]*:`).FindStringIndex(mf[loc[1]:])
	if next == nil {
		return mf[loc[0]:]
	}
	return mf[loc[0] : loc[1]+next[0]]
}

// recipeLines 取目标块里以 Tab 开头的 recipe 行（剔除目标行与注释——注释里的旗标
// 字样不算目标的口径）。
func recipeLines(block string) []string {
	var out []string
	for _, line := range strings.Split(block, "\n") {
		if strings.HasPrefix(line, "\t") {
			out = append(out, line)
		}
	}
	return out
}

func TestMakefileGateContract(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)

	src, err := os.ReadFile(filepath.Join(root, "Makefile"))
	require.NoError(t, err)
	mf := string(src)

	gate := targetRecipe(t, mf, "gate") // 取 "gate:" 到下一个目标定义之间的行
	assert.Regexp(t, `(?m)^gate:\s*fmt-check\s+lint-full\s+license-check\s*$`, mf,
		"gate 首行锁 fmt-check → lint-full → license-check 三步及顺序（单测步是块内 recipe）")
	assert.Contains(t, gate, "-count=1", "gate 单测步须带 -count=1（读 git 索引的守护测试依赖它）")
	assert.Contains(t, mf, "\nfmt-check:")
	assert.Contains(t, targetRecipe(t, mf, "fmt"), "$(GO_FILES)")
	fc := targetRecipe(t, mf, "fmt-check")
	assert.Contains(t, fc, "$(GO_FILES)")
	assert.Contains(t, fc, "goimports -l", "fmt-check 须是 goimports -l 检查形态（零写盘）")
	assert.NotContains(t, fc, " -w ", "fmt-check 是检查门——不带写盘的 -w 形态（防检查门误成写门）")
	assert.NotContains(t, mf, "gate: fmt-check lint-full license-check test-short", "test-short 开发态带缓存，不作门禁")

	// 缺省增量 / -full 闸门：make test 的 recipe 不禁缓存（迭代用），test-full 的 recipe 才是 -count=1 的闸门态
	//（只看 recipe 行：targetRecipe 截到下一目标行，会带入下一目标的注释）
	for _, line := range recipeLines(targetRecipe(t, mf, "test")) {
		assert.NotContains(t, line, "-count=1", "make test 缺省增量——recipe 带 -count=1 即退化成闸门态")
	}
	assert.Contains(t, strings.Join(recipeLines(targetRecipe(t, mf, "test-full")), "\n"), "-count=1", "test-full 是闸门态")
	assert.NotRegexp(t, `(?m)^gate:.*\blint(\s|$)`, mf, "gate 不得回落到增量 lint（须 lint-full）")
	assert.NotContains(t, mf, "\ntest-dev:", "test-dev 已退役")

	// 依赖授权闸经 mooth 钉版 go run——版本可复现；不得改成裸 mooth 二进制
	//（本地版本漂移让闸门行为不可复现；MMOOTH 覆盖缝供开发期预验）
	assert.Regexp(t, `(?m)^MOOTH_VERSION \?= v\d+\.\d+\.\d+$`, mf, "mooth 版本单点钉在 Makefile（升级只改这里）")
	assert.Regexp(t, `(?m)^MMOOTH \?= \$\(GO_CMD\) run github\.com/gomooth/mooth@\$\(MOOTH_VERSION\)$`, mf, "授权闸经 mooth 钉版 go run，不得改成裸二进制")
	assert.Contains(t, mf, "\nlicense-check:", "gate 依赖 license-check 目标")
}

func TestCIGateCallsMakeGate(t *testing.T) {
	root, _ := testhelper.FindProjectRoot()
	b, _ := os.ReadFile(filepath.Join(root, ".gitlab-ci.yml"))
	ci := string(b)
	assert.Regexp(t, `(?m)^\s*- make gate\s*$`, ci)
	assert.NotRegexp(t, `(?m)^\s*- go test`, ci, "CI 不再手写测试命令")
	assert.NotRegexp(t, `(?m)^test:`, ci, "依赖 service 的 test job 已退役")
	assert.Regexp(t, `(?m)^stages:\s*\[gate,\s*build\]`, ci)
	assert.NotContains(t, ci, "services:", "CI 零 service")

	// 反目标锁：格式检查必须单点在 Makefile——CI script 不得再手写格式检查行
	// （历史 gate script 的手写 gofmt -l / goimports -l 随口径收进 make gate 退役）
	assert.NotRegexp(t, `(?m)^\s*-.*\bgofmt\b`, ci, "格式检查单点在 Makefile——CI 不得手写 gofmt 检查行")
	assert.NotRegexp(t, `(?m)^\s*-.*goimports\s+-l`, ci, "格式检查单点在 Makefile——CI 不得手写 goimports -l 检查行")

	// gate job 的 script 锁恰两行：装 goimports + make gate——口径加宽走 Makefile 单点
	script := ciGateScript(t, ci)
	assert.Len(t, script, 2, "gate job script 锁恰两行（口径加宽是 Makefile 的事，CI 只装依赖再调门）")
	assert.Contains(t, script[0], "go install", "第一步只装 goimports")
	assert.Contains(t, script[0], "goimports")
	assert.Equal(t, "make gate", script[1], "第二步恰为 make gate——门禁口径单点在 Makefile")
}

// ciGateScript 截取 .gitlab-ci.yml 里 gate job 的 script 列表项：以 ^gate: 独行
// 定位 job 块（到下一个顶层 job 键为止），收 script: 之后的 ` - ` 列表项。
func ciGateScript(t *testing.T, ci string) []string {
	t.Helper()

	job := regexp.MustCompile(`(?m)^gate:\s*$`).FindStringIndex(ci)
	require.NotNil(t, job, ".gitlab-ci.yml 缺少 gate job")
	block := ci[job[0]:]
	if end := regexp.MustCompile(`(?m)^[a-zA-Z][^\s:]*:`).FindStringIndex(ci[job[1]:]); end != nil {
		block = ci[job[0] : job[1]+end[0]]
	}
	script := regexp.MustCompile(`(?m)^\s+script:\s*$`).FindStringIndex(block)
	require.NotNil(t, script, "gate job 缺少 script:")

	var items []string
	for _, line := range strings.Split(block[script[1]:], "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if !strings.HasPrefix(trimmed, "- ") {
			break
		}
		items = append(items, strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")))
	}
	require.NotEmpty(t, items, "gate job script 为空")
	return items
}

func TestPrePushHookChecksFormat(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)

	b, err := os.ReadFile(filepath.Join(root, ".githooks", "pre-push"))
	require.NoError(t, err, "pre-push 不存在")
	assert.Contains(t, string(b), "fmt-check")

	// 可执行位以 git 索引为准：core.fileMode=false 检出下工作区 mode 会丢执行位
	// （os.Stat 假红），索引 mode 才是 git 传播给克隆者的形态
	cmd := exec.Command("git", "ls-files", "-s", ".githooks/pre-push")
	cmd.Dir = root
	out, err := cmd.Output()
	require.NoError(t, err)
	// mode 是首字段，行首锚定断言——子串匹配理论上会被 blob sha 恰含
	// "100755" 的假命中绕过（hex 字母表重合，概率量级 16^-6）
	assert.Regexp(t, `(?m)^100755 [0-9a-f]{40} \d\t\.githooks/pre-push$`, string(out),
		"pre-push 须以可执行位入库（索引 mode 100755）")
}

// TestMakefileExportsTrimpath 钉死 Makefile 导出 -trimpath 的契约：紧随
// GO_CMD 定义、追加不覆盖、导出给子进程；GOFLAGS 不得写 -count=1
// （全局永久禁缓存，无分档余地——规则既有红线）。
func TestMakefileExportsTrimpath(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)
	src, err := os.ReadFile(filepath.Join(root, "Makefile"))
	require.NoError(t, err)
	mf := string(src)

	goCmd := regexp.MustCompile(`(?m)^GO_CMD=go\s*$`).FindStringIndex(mf)
	require.NotNil(t, goCmd, "Makefile 缺少 GO_CMD=go 定义行")
	next := regexp.MustCompile(`(?m)^TEST_RUNNER=`).FindStringIndex(mf)
	require.NotNil(t, next, "Makefile 缺少 TEST_RUNNER 定义行")
	between := mf[goCmd[1]:next[0]]
	assert.Contains(t, between, "\nGOFLAGS += -trimpath\n", "-trimpath 以追加形式进 GOFLAGS")
	assert.Contains(t, between, "\nexport GOFLAGS\n", "GOFLAGS 须导出，子进程全链继承")

	for _, line := range strings.Split(mf, "\n") {
		if strings.HasPrefix(line, "GOFLAGS") {
			assert.NotContains(t, line, "-count=1", "GOFLAGS 不得写 -count=1")
		}
	}
}

// TestMakefileCleanCallsTestrun 钉死 make clean 经协调器 --clean 清本模块
// 测试二进制缓存（产物已不在 .dist 下，rm -rf 不再顺带释放）；
// 前缀 - 让无 go 环境时 make clean 仍只删文件。
func TestMakefileCleanCallsTestrun(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)
	src, err := os.ReadFile(filepath.Join(root, "Makefile"))
	require.NoError(t, err)
	clean := targetRecipe(t, string(src), "clean")
	assert.Contains(t, clean, "-$(TEST_RUNNER) --clean")
	assert.Contains(t, clean, "rm -rf .dist")
}
