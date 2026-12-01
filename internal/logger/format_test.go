// Package logger_test 验证 [app.log] format 配置接线：FormatText="json" 时
// logger.New 走 JSON handler（落盘行可 JSON 解析且含 level 字段）；空串与
// 未知值保持默认 text（WithFormatString 语义：非 "json" 一律 text）。
package logger_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/logger"
)

// writeProbe 用给定 FormatText 构造 logger 并经 slog.SetDefault 写一条含
// 唯一探针 id 的 Info 日志，返回候选日志文件路径与探针 id。New 为 filelog
// 落盘（非内存 writer），断言即读落盘行；纯单测：目录取 t.TempDir（spec
// 2026-11-28 分层约定——测试不写真实 storage）。写探针前取 d0、写后取 d1，
// 跨午夜窗口下两个日期文件都作为候选（T6 flake 修复：写入后取名会错过
// 探针实际落盘的「昨日」文件）。
func writeProbe(t *testing.T, formatText string) (logFiles []string, probe string) {
	t.Helper()

	dir := t.TempDir()
	probe = fmt.Sprintf("format-probe-%d", time.Now().UnixNano())
	d0 := time.Now().Format("2006-01-02")

	l := logger.New(logger.LogConfig{
		Dir:        dir,
		Level:      "debug",
		FormatText: formatText,
	}, "format-test")
	require.NotNil(t, l)

	old := slog.Default()
	defer slog.SetDefault(old)
	slog.SetDefault(l)
	slog.Info("format probe", "probe_id", probe)

	d1 := time.Now().Format("2006-01-02")
	logFiles = []string{filepath.Join(dir, "format-test", d0+".log")}
	if d1 != d0 {
		logFiles = append(logFiles, filepath.Join(dir, "format-test", d1+".log"))
	}
	return logFiles, probe
}

// findProbeLine 依次试读候选日志文件，返回含探针的行。
func findProbeLine(t *testing.T, logFiles []string, probe string) string {
	t.Helper()

	for _, logFile := range logFiles {
		data, err := os.ReadFile(logFile)
		if err != nil {
			continue // 候选缺失：跨午夜时探针在另一日期文件
		}
		for _, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, probe) {
				return line
			}
		}
	}
	t.Fatalf("应写入含探针 %q 的日志行: %v", probe, logFiles)
	return ""
}

// TestFindProbeLineCandidates 多路径试读逻辑本身：仅第二候选文件存在且含
// 探针行时仍可命中（模拟跨午夜：d0 文件缺失、探针在 d1 文件）。
func TestFindProbeLineCandidates(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "2000-01-01.log")
	existing := filepath.Join(dir, "2000-01-02.log")
	require.NoError(t, os.WriteFile(existing, []byte("noise\nprobe line here\n"), 0o644))

	line := findProbeLine(t, []string{missing, existing}, "probe")
	assert.Equal(t, "probe line here", line)
}

// TestLoggerNewFormatJSON FormatText="json"：slog.SetDefault 后 slog.Info 一条，
// 读 storage/logs/format-test/<今日>.log——行可 JSON 解析且含 level 字段。
func TestLoggerNewFormatJSON(t *testing.T) {
	logFiles, probe := writeProbe(t, "json")
	line := findProbeLine(t, logFiles, probe)

	var hit map[string]any
	require.NoError(t, json.Unmarshal([]byte(line), &hit), "json 格式日志行应可解析: %q", line)

	assert.Equal(t, "INFO", hit["level"], "JSON 行应含 level 字段")
	assert.Equal(t, "format probe", hit["msg"])
}

// TestLoggerNewFormatTextDefault FormatText 空串/未知值：仍走默认 text
// handler（空串语义为 text 而非 JSON），行以 time= 开头、不可按 JSON 解析。
func TestLoggerNewFormatTextDefault(t *testing.T) {
	for _, tc := range []struct{ name, format string }{
		{"empty", ""},
		{"unknown", "yaml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logFiles, probe := writeProbe(t, tc.format)
			line := findProbeLine(t, logFiles, probe)

			assert.True(t, strings.HasPrefix(line, "time="), "text handler 行应以 time= 开头: %q", line)
			var m map[string]any
			assert.Error(t, json.Unmarshal([]byte(line), &m), "text 行不应可 JSON 解析: %q", line)
		})
	}
}
