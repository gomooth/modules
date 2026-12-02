// facade 契约形状守护：account IFacade 是全仓跨模块唯一契约（guard 组合件
// 工厂 + 只读查询），模块拆分演进依赖其形状稳定——签名漂移即消费方全仓
// 波及。守护为源文本对拍（同 lang_consistency 词条守护手法：不 import 被
// 守护包，平台层零模块 import 兼容）。违规检测抽为纯函数
// facadeShapeViolations（fixture 自测直调，同 TestConsistencyLogicDetects
// 先例）：冻结方法签名逐字匹配（防漂移）+ 接口非注释行白名单（已登记方法
// ∪ 恰一行 fwmod.IFacade 嵌入——防未登记新增/额外嵌入扩面/下划线方法绕过）
// + 单例出口锁定。新增跨模块出口 = 有意识改本冻结清单，登记制。
package archtest

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"server-api/testhelper"
)

// facadeFrozen 冻结清单：方法名 → 签名串（精确比较——方法行剥行内注释后
// 须与签名串全等，尾部任何漂移即红）。与 modules/account/facade.go 现状
// 逐字对齐；演进签名须同步本表并过 fixture 自测。
var facadeFrozen = map[string]string{
	"UserGuard":              "UserGuard() []gin.HandlerFunc",
	"AdminGuard":             "AdminGuard() []gin.HandlerFunc",
	"OpenapiAuth":            "OpenapiAuth() []gin.HandlerFunc",
	"OpenapiAuthWithoutSign": "OpenapiAuthWithoutSign() []gin.HandlerFunc",
	"ParseOpenAPP":           "ParseOpenAPP(ctx context.Context) (OpenAPPBrief, error)",
	"UserBriefs":             "UserBriefs(ctx context.Context, ids ...int64) ([]UserBrief, error)",
	"HasAnyRole":             "HasAnyRole(ctx context.Context, userID int64, roles ...string) (bool, error)",
	"RoleName":               "RoleName(genre uint8) string",
}

// facadeMethodLineRe 接口体内方法行识别：导出标识符（含下划线，防绕过）+ 左括号。
var facadeMethodLineRe = regexp.MustCompile(`^([A-Z][A-Za-z0-9_]*)\(`)

// facadeShapeViolations 返回 facade 契约形状违规描述列表（纯函数，fixture 自测直调）：
// ① 接口块定位失败；② 冻结签名漂移；③ 未登记方法（含下划线名）；④ 嵌入行
// 白名单违例（须恰一行 fwmod.IFacade）；⑤ 单例出口漂移。
func facadeShapeViolations(text string) []string {
	var vs []string

	startRe := regexp.MustCompile(`(?m)^type IFacade interface \{`)
	loc := startRe.FindStringIndex(text)
	if loc == nil {
		return append(vs, "未找到 type IFacade interface 声明——契约出口形态漂移")
	}
	end := regexp.MustCompile(`(?m)^}`).FindStringIndex(text[loc[1]:])
	if end == nil {
		return append(vs, "IFacade 接口块未闭合")
	}
	block := text[loc[1] : loc[1]+end[0]]

	var embeds []string
	for _, line := range strings.Split(block, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			continue
		}
		if m := facadeMethodLineRe.FindStringSubmatch(trimmed); m != nil {
			name := m[1]
			frozen, ok := facadeFrozen[name]
			if !ok {
				vs = append(vs, fmt.Sprintf("facade 接口存在未登记方法 %s——新增跨模块出口须登记进 facadeFrozen（登记制，防契约面无意识扩大）", name))
				continue
			}
			sig := strings.TrimSpace(strings.SplitN(trimmed, "//", 2)[0])
			if sig != frozen {
				vs = append(vs, fmt.Sprintf("facade 契约方法 %s 签名漂移：期望 %q 实际 %q——契约守护红灯，改签名须同步冻结清单并重估全仓消费方", name, frozen, sig))
			}
			continue
		}
		// 非注释非方法行 = 嵌入行（剥行内注释取首个 token）
		embeds = append(embeds, strings.Fields(trimmed)[0])
	}
	if len(embeds) != 1 || embeds[0] != "fwmod.IFacade" {
		vs = append(vs, fmt.Sprintf("IFacade 嵌入行白名单违例：期望恰一行 fwmod.IFacade，实际 %d 行 %v——家族封印基座唯一，额外嵌入即扩面", len(embeds), embeds))
	}

	if !strings.Contains(text, "var Facade IFacade = &facade{}") {
		vs = append(vs, "facade 单例出口 var Facade 形态漂移（测试替身唯一可换点契约）")
	}
	return vs
}

func TestFacadeShapeLocked(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join(root, "modules", "account", "facade.go"))
	require.NoError(t, err)

	for _, v := range facadeShapeViolations(string(raw)) {
		t.Error(v)
	}
}

// fixtureFacade 合规基线文本（fixture 自测用，结构同真实 facade.go 的接口块
// 与单例出口形态）。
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

func TestFacadeShapeLogicDetects(t *testing.T) {
	t.Run("合规基线零违规", func(t *testing.T) {
		require.Empty(t, facadeShapeViolations(fixtureFacade))
	})
	t.Run("家族基座丢失被检出", func(t *testing.T) {
		broken := strings.Replace(fixtureFacade, "\tfwmod.IFacade\n", "", 1)
		require.NotEmpty(t, facadeShapeViolations(broken))
	})
	t.Run("额外嵌入扩面被检出", func(t *testing.T) {
		broken := strings.Replace(fixtureFacade, "\tfwmod.IFacade\n", "\tfwmod.IFacade\n\tother.IFacade\n", 1)
		require.NotEmpty(t, facadeShapeViolations(broken))
	})
	t.Run("下划线方法未登记被检出", func(t *testing.T) {
		broken := strings.Replace(fixtureFacade, "\tRoleName(genre uint8) string\n", "\tRoleName(genre uint8) string\n\tUser_Foo() error\n", 1)
		vs := facadeShapeViolations(broken)
		require.NotEmpty(t, vs)
		require.Contains(t, strings.Join(vs, "\n"), "User_Foo")
	})
	t.Run("未登记常规方法被检出", func(t *testing.T) {
		broken := strings.Replace(fixtureFacade, "\tRoleName(genre uint8) string\n", "\tRoleName(genre uint8) string\n\tExtraThing() error\n", 1)
		vs := facadeShapeViolations(broken)
		require.NotEmpty(t, vs)
		require.Contains(t, strings.Join(vs, "\n"), "ExtraThing")
	})
	t.Run("冻结签名漂移被检出", func(t *testing.T) {
		broken := strings.Replace(fixtureFacade, "\tUserGuard() []gin.HandlerFunc\n", "\tUserGuard() []gin.HandlerFunc2\n", 1)
		require.NotEmpty(t, facadeShapeViolations(broken))
	})
	t.Run("单例出口漂移被检出", func(t *testing.T) {
		broken := strings.Replace(fixtureFacade, "var Facade IFacade = &facade{}", "var Facade = &facade{}", 1)
		require.NotEmpty(t, facadeShapeViolations(broken))
	})
}
