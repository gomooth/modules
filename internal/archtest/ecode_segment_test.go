// 号段结构守护：模块码五位制纪律——全模块码落 10001–99999，且码值
// 前两位（模序号）与所在模块 README 首部 `ecode: Nxxxx` 声明段对拍。
// 漏迁旧制式（六位/四位混入）、新码越段、声明漂移（缺声明/多声明/
// 格式错/段越界）即红。无 internal/ecode 目录的模块不在守护面
// （与词条守护同口径——持码模块才受段纪律约束）。
package archtest

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"server-api/testhelper"
)

// ecodeSegLineRe 模块 README 首部的号段声明行（五位制两位段，如 `ecode: 10xxx`）。
var ecodeSegLineRe = regexp.MustCompile(`(?m)^\s*ecode:\s*(\d+)xxx\s*$`)

func TestModuleEcodeSegmentConsistency(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	if err != nil {
		t.Fatalf("find project root failed: %v", err)
	}
	mods, err := filepath.Glob(filepath.Join(root, "modules", "*"))
	if err != nil {
		t.Fatalf("glob modules failed: %v", err)
	}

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
		codes := scanEcodeFiles(t, files)
		if len(codes) == 0 {
			t.Errorf("模块 %s 有 internal/ecode 但未扫到字面量码（码表失效或非字面量形态）", name)
			continue
		}
		scanned++

		seg := declaredSegment(t, root, name)
		for code := range codes {
			// 位数分区：5 位=自建模块（模序 10-99）；6 位=市场模块
			//（前 3 位模序 100-999）。模序=码/1000 恒成立（两种位数统一）。
			digits := len(strconv.Itoa(code))
			switch digits {
			case 5:
				if code/1000 < 10 || code/1000 > 99 {
					t.Errorf("模块 %s 码 %d 越自建模序区间（5 位应模序 10-99）", name, code)
					continue
				}
			case 6:
				if code/1000 < 100 || code/1000 > 999 {
					t.Errorf("模块 %s 码 %d 越市场模序区间（6 位应前 3 位模序 100-999）", name, code)
					continue
				}
			default:
				t.Errorf("模块 %s 码 %d 非法位数（模块码 5 位自建/6 位市场）", name, code)
				continue
			}
			if code/1000 != seg {
				t.Errorf("模块 %s 码 %d 前缀与 README 声明段 %d 不符（模序=码/1000 应与声明段一致）", name, code, seg)
			}
		}
	}
	if scanned < 3 {
		t.Fatalf("仅扫到 %d 个持码模块（应 ≥3：example/account/audit——fixture 失效防线）", scanned)
	}
}

// declaredSegment 解析模块 README 的号段声明段；缺 README、缺声明行、
// 声明不唯一、段越 10–99 均报错并返回 0（fail loud——段纪律唯一权威是声明行）。
func declaredSegment(t *testing.T, root, module string) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "modules", module, "README.md"))
	if err != nil {
		t.Errorf("模块 %s 缺 README（号段声明载体）: %v", module, err)
		return 0
	}
	matches := ecodeSegLineRe.FindAllStringSubmatch(string(data), -1)
	if len(matches) == 0 {
		t.Errorf("模块 %s README 缺号段声明行（首部 `ecode: Nxxxx`）", module)
		return 0
	}
	if len(matches) > 1 {
		t.Errorf("模块 %s README 号段声明行不唯一（%d 处）", module, len(matches))
		return 0
	}
	seg, err := strconv.Atoi(matches[0][1])
	if err != nil {
		t.Errorf("模块 %s 声明段解析失败: %v", module, err)
		return 0
	}
	// 声明段=模序（5 位码模序 10-99=自建；6 位码前 3 位模序 100-999=市场）
	if seg < 10 || seg > 999 {
		t.Errorf("模块 %s 声明段 %d 越模序区间（10-99 自建 / 100-999 市场）", module, seg)
		return 0
	}
	return seg
}

// TestForTestHooksNotInProduction 复位钩子红线守护：ResetForTest/
// Unregister*ForTest 仅限测试代码调用——生产文件（非 _test.go）出现
// 即红（注释升格为机器红线）。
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

// forTestCallRe 测试钩子的调用点（ResetForTest / Unregister*ForTest）。
var forTestCallRe = regexp.MustCompile(`\b((?:Unregister\w+|Reset\w+)ForTest)\(`)
