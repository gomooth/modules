// Package logger_test 验证 [app.log] stdout_only 配置接线：StdoutOnly=true
// 时 logger.New 走控制台 logger（构造期捕获 os.Stdout——测试先换管再建），
// 不建目录、不落文件；format="json" 输出可解析 JSON 行、空串保持 text。
// 缺省 false 维持 file logger 落盘现状（复用 format_test 探针件）。
package logger_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/logger"
)

// captureStdout 把 os.Stdout 换成管道并返回读取函数。console logger 在构造
// 期捕获 os.Stdout，必须先换管再调 logger.New；读取函数关写端触发读侧
// goroutine 的 ReadAll 收尾（无死锁），随后还原 stdout。t.Cleanup 兜底
// 还原并关闭两端 fd（重复关闭仅返回错误、无害）。
func captureStdout(t *testing.T) func() string {
	t.Helper()

	r, w, err := os.Pipe()
	require.NoError(t, err)

	var buf bytes.Buffer
	done := make(chan struct{})
	go func() {
		_, _ = buf.ReadFrom(r)
		close(done)
	}()

	old := os.Stdout
	os.Stdout = w
	t.Cleanup(func() {
		os.Stdout = old
		_ = w.Close()
		_ = r.Close()
	})

	return func() string {
		os.Stdout = old
		require.NoError(t, w.Close()) // 关写端 → goroutine ReadAll 返回
		<-done
		_ = r.Close()
		return buf.String()
	}
}

// stdoutProbeLine 从捕获的控制台输出中取含探针串的行。
func stdoutProbeLine(t *testing.T, out, needle string) string {
	t.Helper()

	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, needle) {
			return line
		}
	}
	t.Fatalf("控制台输出应含探针 %q 的行，实际: %q", needle, out)
	return ""
}

// writeStdoutProbe 以给定配置构造 logger 并经 slog.SetDefault 写一条唯一
// 探针 Info 日志，返回读取函数与探针串。与 format_test.writeProbe 同形，
// 差异仅在 stdout_only 分支经管道捕获而非读落盘文件。
func writeStdoutProbe(t *testing.T, cnf logger.LogConfig) (func() string, string) {
	t.Helper()

	read := captureStdout(t)
	probe := "stdout probe"

	l := logger.New(cnf, "stdout-test")
	require.NotNil(t, l)

	old := slog.Default()
	t.Cleanup(func() { slog.SetDefault(old) })
	slog.SetDefault(l)
	slog.Info(probe, "k", "v")

	return read, probe
}

// TestLoggerNewStdoutOnlyWritesJSONToStdout StdoutOnly=true + format="json"：
// 控制台输出行可 JSON 解析，msg/level/自定义键齐备（console logger 在
// v0.5.7 起遵循 format 选项）。
func TestLoggerNewStdoutOnlyWritesJSONToStdout(t *testing.T) {
	read, probe := writeStdoutProbe(t, logger.LogConfig{
		StdoutOnly: true,
		Level:      "debug",
		FormatText: "json",
	})

	line := stdoutProbeLine(t, read(), probe)

	var hit map[string]any
	require.NoError(t, json.Unmarshal([]byte(line), &hit), "json 格式控制台行应可解析: %q", line)
	assert.Equal(t, "INFO", hit["level"])
	assert.Equal(t, probe, hit["msg"])
	assert.Equal(t, "v", hit["k"])
}

// TestLoggerNewStdoutOnlyCreatesNoDir StdoutOnly=true：不建目录——深层
// Dir 路径构造 logger 后 os.Stat 仍 IsNotExist。
func TestLoggerNewStdoutOnlyCreatesNoDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "deep", "nested")

	l := logger.New(logger.LogConfig{
		Dir:        dir,
		StdoutOnly: true,
		Level:      "debug",
	}, "stdout-test")
	require.NotNil(t, l)

	_, err := os.Stat(dir)
	require.True(t, errors.Is(err, os.ErrNotExist),
		"stdout_only 不得创建目录 %s: err=%v", dir, err)
}

// TestLoggerNewStdoutOnlyTextWhenFormatEmpty StdoutOnly=true + format 空串：
// 走默认 text handler（WithFormatString 语义：非 "json" 一律 text），
// 行以 time= 开头。
func TestLoggerNewStdoutOnlyTextWhenFormatEmpty(t *testing.T) {
	read, probe := writeStdoutProbe(t, logger.LogConfig{
		StdoutOnly: true,
		Level:      "debug",
		FormatText: "",
	})

	line := stdoutProbeLine(t, read(), probe)
	assert.True(t, strings.HasPrefix(line, "time="), "text handler 行应以 time= 开头: %q", line)
}

// TestLoggerNewDefaultStillWritesFile StdoutOnly 缺省 false：维持现状——
// file logger 落盘可读到探针行（复用 format_test 的 writeProbe/findProbeLine）。
func TestLoggerNewDefaultStillWritesFile(t *testing.T) {
	logFiles, probe := writeProbe(t, "")
	findProbeLine(t, logFiles, probe)
}

// shipCapture tiny fake ship handler：登记 Handle 收到的消息（stdout_only
// 扇出验证用；派生方法共享实例——fake 只记录消息）。
type shipCapture struct {
	mu  sync.Mutex
	msg []string
}

func (f *shipCapture) Enabled(context.Context, slog.Level) bool { return true }

func (f *shipCapture) Handle(_ context.Context, r slog.Record) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.msg = append(f.msg, r.Message)
	return nil
}

func (f *shipCapture) WithAttrs([]slog.Attr) slog.Handler { return f }
func (f *shipCapture) WithGroup(string) slog.Handler      { return f }

// messages 返回已收消息快照。
func (f *shipCapture) messages() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.msg...)
}

// TestLoggerNewStdoutOnlyWithShipStillShipsAndWritesStdout stdout_only 与
// ship 同开互不遮蔽：stdout_only 只免本地目录与文件、不免远端扇出——记录
// 双写控制台（JSON 行）与 ship 槽，目录仍不创建。
func TestLoggerNewStdoutOnlyWithShipStillShipsAndWritesStdout(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "deep", "nested")
	read := captureStdout(t)

	fake := &shipCapture{}
	t.Cleanup(func() { logger.SetShipHandler(nil) })

	l := logger.New(logger.LogConfig{
		Dir:        dir,
		StdoutOnly: true,
		FormatText: "json",
		Level:      "debug",
		Ship:       logger.LogShipConfig{Enabled: true},
	}, "stdout-ship-test")
	require.NotNil(t, l)
	logger.SetShipHandler(fake)

	probe := "stdout-ship probe"
	l.Info(probe, "k", "v")

	line := stdoutProbeLine(t, read(), probe)
	var hit map[string]any
	require.NoError(t, json.Unmarshal([]byte(line), &hit), "json 格式控制台行应可解析: %q", line)
	assert.Equal(t, probe, hit["msg"])

	require.Len(t, fake.messages(), 1, "stdout_only 形态远端扇出应照常收到记录")
	assert.Equal(t, probe, fake.messages()[0])

	_, err := os.Stat(dir)
	require.True(t, errors.Is(err, os.ErrNotExist),
		"stdout_only 不得创建目录 %s: err=%v", dir, err)
}
