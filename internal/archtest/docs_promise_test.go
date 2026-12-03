// 文档行为承诺锚守护：docs 内行为承诺只活在文档里是结构性风险（失真无
// 检测），本守护把承诺拉进测试面——标记约定：行为承诺句尾内联
// 「（守护测试：`TestXxx`、`TestYyy`）」或「（未守护）」（显式声明而非
// 待修清单）。守护为源文本对拍（同 facade_shape 冻结清单手法：不编译不执行，
// 只验锚引用的测试函数在全仓 *_test.go 真实声明）。防的是锚烂（测试改名
// /删除即红）与格式手滑；新承诺不加标对守护不可见——机制已知边界。
// 违规检测抽为纯函数 docsPromiseScan（fixture 自测直调，同
// TestFacadeShapeLogicDetects 先例）：围栏代码块内标记跳过（文档讲解
// 标记约定本身时不误报）、含「守护测试：」的行每个标记均须匹配锚正则
// 否则整行计入格式违规、「（未守护）」仅计数不作断言对象。
package archtest

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"server-api/testhelper"
)

// 标记形态（docs 编辑侧与守护侧共用约定）：
// 已守护 = 承诺句尾「（守护测试：`TestXxx`、`TestYyy`）」（全角冒号与括号）
// 未守护 = 承诺句尾「（未守护）」或「（未守护——理由）」（理由不出括号语义边界）
const docsPromiseMarker = "守护测试："

// docsPromiseAnchoredRe 锚标记整段形态：全角冒号起、反引号包名、顿号
// 分隔、全角右括号收尾。含标记字样但不匹配此形态的行计格式违规。
var docsPromiseAnchoredRe = regexp.MustCompile("守护测试：((?:`Test\\w+`(?:、`Test\\w+`)*)）)")

var docsPromiseTestNameRe = regexp.MustCompile("`(Test\\w+)`")

// docsPromiseUnguardedRe 未守护声明形：「（未守护）」精确形与
// 「（未守护——理由）」扩展形（理由不出括号语义边界），按出现次数计数。
var docsPromiseUnguardedRe = regexp.MustCompile("（未守护[^）]*）")

const (
	docsPromiseHalfColon     = "守护测试:" // 半角冒号形态（输入法高发手滑）——触发即判格式违规
	docsPromiseHalfUnguarded = "(未守护"  // 半角括号形态——同上
)

// docsPromiseScan 扫描单份文档内容：围栏代码块内标记跳过（``` 与 ~~~，
// 含引用块内围栏——剥离开头引用前缀后判定；文档讲解标记约定本身时不误报）；
// 含「守护测试：」的行每个标记均须匹配锚正则否则整行计入格式违规，半角
// 冒号形态同判；「（未守护[——理由]）」按出现次数计数；文件结尾围栏未闭合
// 时报违规（其后标记不在守护面，防静默漏检）。返回锚名全集、格式违规行
// （含围栏未闭合合成行）、未守护计数。
func docsPromiseScan(content string) (anchors []string, malformed []string, unguarded int) {
	inFence := false
	for _, line := range strings.Split(content, "\n") {
		fenceProbe := strings.TrimLeft(line, "> \t")
		if strings.HasPrefix(fenceProbe, "```") || strings.HasPrefix(fenceProbe, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}

		unguarded += len(docsPromiseUnguardedRe.FindAllStringIndex(line, -1))

		if strings.Contains(line, docsPromiseHalfUnguarded) {
			malformed = append(malformed, line)
			continue
		}
		if strings.Contains(line, docsPromiseMarker) || strings.Contains(line, docsPromiseHalfColon) {
			matches := docsPromiseAnchoredRe.FindAllStringSubmatch(line, -1)
			// 触发串出现次数必须与合规匹配数对账：一行含多个标记时逐一
			// 提取（双标记行的后续锚同样进存在性对拍面）；任一标记破损
			// （含「守护测试：」形但未匹配锚正则）即整行判格式违规；
			// 半角冒号形态恒不匹配全角正则，一并拦截。
			if strings.Contains(line, docsPromiseHalfColon) || len(matches) != strings.Count(line, docsPromiseMarker) {
				malformed = append(malformed, line)
				continue
			}
			for _, m := range matches {
				for _, n := range docsPromiseTestNameRe.FindAllStringSubmatch(m[1], -1) {
					anchors = append(anchors, n[1])
				}
			}
		}
	}
	if inFence {
		malformed = append(malformed, "「围栏未闭合」——文件结尾仍在围栏内，其后标记不在守护扫描面")
	}
	return anchors, malformed, unguarded
}

// collectTestFuncNames 收集全仓 *_test.go 的顶层测试函数声明名（源文本
// 匹配 `func TestXxx(`，不编译不执行——锚存在性即守护语义，测试可跑性
// 归测试自身）。跳过构建产物与临时目录；符号链接不跟随（.ai-docs 天然
// 不入扫描面）。
func collectTestFuncNames(root string) (map[string]struct{}, error) {
	declRe := regexp.MustCompile(`(?m)^func (Test\w+)\(`)
	skip := map[string]struct{}{
		".git":         {},
		".dist":        {},
		".superpowers": {},
		"testdata":     {},
	}

	names := make(map[string]struct{})
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if _, ok := skip[d.Name()]; ok {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range declRe.FindAllStringSubmatch(string(raw), -1) {
			names[m[1]] = struct{}{}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return names, nil
}

// fixtureDocsPromise 合规基线文本：一句双锚承诺、一句未守护、普通行文、
// 围栏代码块内的示例标记（应跳过）、一句手滑格式行。
const fixtureDocsPromise = "- 承诺A（守护测试：`TestOne`、`TestTwo`）\n" +
	"- 承诺B（未守护）\n" +
	"普通行文提及守护与测试，不触发任何判定。\n" +
	"```go\n" +
	"- 代码块内示例（守护测试：`TestInFence`）\n" +
	"```\n" +
	"- 手滑行 守护测试：TestBare\n"

func TestDocsPromiseScanLogicDetects(t *testing.T) {
	t.Run("合规基线", func(t *testing.T) {
		base := strings.ReplaceAll(fixtureDocsPromise, "- 手滑行 守护测试：TestBare\n", "")
		anchors, malformed, unguarded := docsPromiseScan(base)
		require.Equal(t, []string{"TestOne", "TestTwo"}, anchors)
		require.Empty(t, malformed)
		require.Equal(t, 1, unguarded)
	})

	t.Run("围栏内标记跳过", func(t *testing.T) {
		only := "```go\n- 代码块内示例（守护测试：`TestInFence`）\n```\n"
		anchors, malformed, unguarded := docsPromiseScan(only)
		require.Empty(t, anchors)
		require.Empty(t, malformed)
		require.Equal(t, 0, unguarded)
	})

	t.Run("手滑检出", func(t *testing.T) {
		_, malformed, _ := docsPromiseScan(fixtureDocsPromise)
		require.Len(t, malformed, 1)
		require.Contains(t, malformed[0], "守护测试：TestBare")
	})

	t.Run("漏闭合检出", func(t *testing.T) {
		broken := "- 承诺A（守护测试：`TestOne`、`TestTwo`\n"
		_, malformed, _ := docsPromiseScan(broken)
		require.Len(t, malformed, 1)
	})

	t.Run("多锚顿号解析", func(t *testing.T) {
		base := strings.ReplaceAll(fixtureDocsPromise, "- 手滑行 守护测试：TestBare\n", "")
		anchors, _, _ := docsPromiseScan(base)
		require.Equal(t, []string{"TestOne", "TestTwo"}, anchors)
	})

	t.Run("双标记行全提取", func(t *testing.T) {
		two := "- 承诺A（守护测试：`TestOne`）与后续承诺（守护测试：`TestTwo`）\n"
		anchors, malformed, _ := docsPromiseScan(two)
		require.Equal(t, []string{"TestOne", "TestTwo"}, anchors)
		require.Empty(t, malformed)
	})

	t.Run("双标记行第二标记破损检出", func(t *testing.T) {
		broken := "- 承诺A（守护测试：`TestOne`）与后续承诺 守护测试：TestBare\n"
		anchors, malformed, _ := docsPromiseScan(broken)
		require.Empty(t, anchors, "破损行整行判格式违规、锚不提取（修复后重新全绿）")
		require.Len(t, malformed, 1)
	})

	t.Run("未守护扩展形计数", func(t *testing.T) {
		ext := "- 承诺B（未守护——mooth 仓域行为）\n- 承诺C（未守护）\n"
		_, _, unguarded := docsPromiseScan(ext)
		require.Equal(t, 2, unguarded)
	})

	t.Run("同行多处未守护按出现计数", func(t *testing.T) {
		two := "- 承诺A（未守护）与承诺B（未守护——理由）\n"
		_, _, unguarded := docsPromiseScan(two)
		require.Equal(t, 2, unguarded)
	})

	t.Run("半角冒号触发检出", func(t *testing.T) {
		half := "- 承诺A 守护测试:`TestOne`)\n"
		_, malformed, _ := docsPromiseScan(half)
		require.Len(t, malformed, 1)
	})

	t.Run("半角未守护检出", func(t *testing.T) {
		half := "- 承诺A(未守护)\n"
		_, malformed, _ := docsPromiseScan(half)
		require.Len(t, malformed, 1)
	})

	t.Run("波浪线围栏跳过", func(t *testing.T) {
		tilde := "~~~\n- 示例（守护测试：`TestInTilde`）\n~~~\n"
		anchors, _, unguarded := docsPromiseScan(tilde)
		require.Empty(t, anchors)
		require.Equal(t, 0, unguarded)
	})

	t.Run("引用块内围栏跳过", func(t *testing.T) {
		quoted := "> ```go\n> - 示例（守护测试：`TestInQuote`）\n> ```\n"
		anchors, _, _ := docsPromiseScan(quoted)
		require.Empty(t, anchors)
	})

	t.Run("奇数围栏报告", func(t *testing.T) {
		odd := "```go\n- 示例（守护测试：`TestAfterOdd`）\n"
		anchors, malformed, _ := docsPromiseScan(odd)
		require.Empty(t, anchors, "未闭合围栏内的标记不在守护面")
		require.Len(t, malformed, 1)
		require.Contains(t, malformed[0], "围栏未闭合")
	})
}

// TestDocsPromiseAnchors 文档行为承诺锚守护（真实扫描面：根 README.md +
// docs/*.md）：①含「守护测试：」标记的行必须格式合规（窄域宽松检测防手滑）；
// ②锚引用的测试函数须在全仓 *_test.go 真实声明——锚烂（测试改名/删除）即红；
// ③「（未守护）」为显式声明仅统计，不作断言对象。扫描文件数下限防 glob
// 断链的恒真。
func TestDocsPromiseAnchors(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)

	files, err := filepath.Glob(filepath.Join(root, "docs", "*.md"))
	require.NoError(t, err)
	files = append(files, filepath.Join(root, "README.md"))
	require.GreaterOrEqual(t, len(files), 9, "扫描面塌缩：docs/*.md + 根 README.md 应 ≥9 个文件")

	testFuncs, err := collectTestFuncNames(root)
	require.NoError(t, err)
	require.NotEmpty(t, testFuncs, "测试函数采集面塌缩：全仓 *_test.go 应有声明")

	var anchored, unguarded int
	for _, f := range files {
		raw, err := os.ReadFile(f)
		require.NoError(t, err, "读取文档失败: %s", f)
		anchors, malformed, ug := docsPromiseScan(string(raw))
		unguarded += ug
		anchored += len(anchors)
		for _, line := range malformed {
			t.Errorf("%s 存在格式不合规的承诺标记行（含「守护测试：」但未匹配锚格式）：%s", filepath.Base(f), line)
		}
		for _, name := range anchors {
			if _, ok := testFuncs[name]; !ok {
				t.Errorf("%s 锚引用的测试函数不存在（测试改名/删除须同步文档标记）：%s", filepath.Base(f), name)
			}
		}
	}
	t.Logf("文档承诺守护面：已守护锚 %d 处 / 未守护 %d 处 / 扫描文件 %d 个", anchored, unguarded, len(files))

	require.GreaterOrEqual(t, anchored, minDocsPromiseAnchored,
		"承诺守护面塌缩：已守护锚计数低于下限——检查扫描面（glob/根定位）或标记是否被批量剥离")
	require.GreaterOrEqual(t, unguarded, minDocsPromiseUnguarded,
		"未守护声明计数低于下限——「（未守护）」是显式声明，批量剥离须有意识地重标定本下限")
}

// 计数下限：2026-12-02 全量走查实测（已守护锚 186 / 未守护 52，扩展形
// 「（未守护——理由）」按出现计数），各留 10/3 余量——防 glob 断链与标记
// 面渐进塌缩的恒真（实测校准手法同 rules 注入预算守护）；文档结构重整
// 导致计数大幅变动时，有意识地重标定本常量。
const (
	minDocsPromiseAnchored  = 176
	minDocsPromiseUnguarded = 49
)
