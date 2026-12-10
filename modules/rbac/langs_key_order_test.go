package rbac

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"server-api/testhelper"
)

// TestRbacLangsKeyOrder rbac 词条文件键序守护：langs/*.json（zh-CN、en-US）
// 的错误 KEY 按 code 数值升序（字符串字典序会让 101xxx 之外的段倒挂，
// 手工加码易乱序）。json.Decoder 流式按输入序出键，天然保序检测；
// 乱序时报出第一个越界键的位置。
func TestRbacLangsKeyOrder(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	if err != nil {
		t.Fatalf("find project root failed: %v", err)
	}
	files, err := filepath.Glob(filepath.Join(root, "modules", "rbac", "langs", "*.json"))
	if err != nil {
		t.Fatalf("glob langs 失败: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("未扫到任何 rbac 词条 json——键序守护失效（fixture 级问题）")
	}
	for _, f := range files {
		assertLangsKeyOrder(t, f)
	}
}

// assertLangsKeyOrder 断言单个词条文件键为 code 数值升序（首个乱序键即报）。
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
			t.Errorf("%s 键序非 code 升序：%d 出现在 %d 之后（手工加码请保持数值升序）", path, code, prev)
			return
		}
		prev = code
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			t.Errorf("%s 解码值失败（键 %q）: %v", path, key, err)
			return
		}
	}
}
