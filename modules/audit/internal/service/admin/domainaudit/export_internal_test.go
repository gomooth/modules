package domainaudit

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestCsvSafe 公式注入防护六分支直测：首字符为 =/+/-/@/Tab/CR 时加 ' 前缀；
// 普通值（含 @ 中缀）与空串原样返回。
func TestCsvSafe(t *testing.T) {
	for _, c := range []struct {
		name string
		in   string
		want string
	}{
		{"等号", "=cmd|' /c calc'!A0", "'=cmd|' /c calc'!A0"},
		{"加号", "+1-2345", "'+1-2345"},
		{"减号", "-2+3|sum", "'-2+3|sum"},
		{"艾特", "@x", "'@x"},
		{"Tab", "\t9", "'\t9"},
		{"CR", "\r9", "'\r9"},
		{"普通值不加前缀", "svc-export@t.com", "svc-export@t.com"},
		{"空串原样", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, csvSafe(c.in), "in=%q", c.in)
		})
	}
}
