package testhelper

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestJSONDuplicateKeyBaseline 经典 encoding/json 在 Go 1.27（v2 后端）下
// 保持宽容兼容语义的行为基线。若未来 Go 版本使以下任一断言失败，说明默认
// 行为发生严格化，需评估业务影响并考虑 GOEXPERIMENT 回退。
func TestJSONDuplicateKeyBaseline(t *testing.T) {
	var m map[string]int
	require.NoError(t, json.Unmarshal([]byte(`{"a":1,"a":2}`), &m))
	// 重复 key 不报错，后者覆盖
	require.Equal(t, 2, m["a"])
}

func TestJSONInvalidUTF8Baseline(t *testing.T) {
	var s struct{ S string }
	raw := "{\"s\":\"" + string([]byte{0xFF}) + "\"}"
	require.NoError(t, json.Unmarshal([]byte(raw), &s))
	// 无效字节替换为 U+FFFD，不报错
	require.True(t, strings.ContainsRune(s.S, '\uFFFD'))
}
