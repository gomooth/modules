package adminapitest

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// captureLogs 捕获默认 logger 的 INFO 及以上日志到缓冲（t.Cleanup 恢复缺省）；
// JSON 形态便于按级别断言——守卫链拒绝属设计性告警路径，经缓冲断言留痕，
// 用例输出保持干净。
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	logs := &bytes.Buffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return logs
}

// logHas 缓冲日志中是否存在指定级别（slog 级别名：INFO/WARN/ERROR）且消息含
// 指定子串的记录。
func logHas(logs *bytes.Buffer, level, msgPart string) bool {
	var rec struct {
		Level string `json:"level"`
		Msg   string `json:"msg"`
	}
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		if line == "" {
			continue
		}
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			continue
		}
		if rec.Level == level && strings.Contains(rec.Msg, msgPart) {
			return true
		}
	}
	return false
}
