// Package logger 内部测试：本地形态日志器 LocalOnly——扇出之前的 base 日志器，
// 只写本地、不经远端扇出（otel 导出失败的错误行走它，避免再入上云管道）。
package logger

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordingRemote 记录 Handle 调用的假远端 handler。
type recordingRemote struct {
	mu     sync.Mutex
	handed []string
}

func (r *recordingRemote) Enabled(context.Context, slog.Level) bool { return true }
func (r *recordingRemote) Handle(_ context.Context, rec slog.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.handed = append(r.handed, rec.Message)
	return nil
}
func (r *recordingRemote) WithAttrs([]slog.Attr) slog.Handler { return r }
func (r *recordingRemote) WithGroup(string) slog.Handler      { return r }

func (r *recordingRemote) messages() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.handed...)
}

// localProbeLine 在本地文件里找含探针的行。
func localProbeLine(t *testing.T, dir, category, probe string) string {
	t.Helper()
	logFile := filepath.Join(dir, category, time.Now().Format("2006-01-02")+".log")
	data, err := readFileLines(logFile)
	require.NoError(t, err, "本地日志文件应已落盘")
	for _, line := range data {
		if strings.Contains(line, probe) {
			return line
		}
	}
	t.Fatalf("本地日志应含探针 %q", probe)
	return ""
}

func readFileLines(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return strings.Split(string(data), "\n"), nil
}

// TestLocalOnlyFallsBackToDefaultWhenUnset 未经 New 装配：回落 slog.Default()。
func TestLocalOnlyFallsBackToDefaultWhenUnset(t *testing.T) {
	ResetLocalOnlyForTest()
	defer ResetLocalOnlyForTest()

	old := slog.Default()
	defer slog.SetDefault(old)
	custom := slog.New(slog.NewTextHandler(&strings.Builder{}, nil))
	slog.SetDefault(custom)

	assert.Same(t, custom, LocalOnly())
}

// TestLocalOnlyReturnsBaseWithoutFanout ship 开启时：LocalOnly 是扇出之前的 base——
// 经它写日志只落本地文件，远端槽里挂着的假远端一条也收不到。
func TestLocalOnlyReturnsBaseWithoutFanout(t *testing.T) {
	ResetLocalOnlyForTest()
	defer ResetLocalOnlyForTest()
	SetShipHandler(nil)
	t.Cleanup(func() { SetShipHandler(nil) })

	dir := t.TempDir()
	_ = New(LogConfig{Dir: dir, Level: "debug", Ship: LogShipConfig{Enabled: true}}, "local-only")

	remote := &recordingRemote{}
	SetShipHandler(remote)

	l := LocalOnly()
	_, isFanout := l.Handler().(*fanoutHandler)
	assert.False(t, isFanout, "LocalOnly 不应是扇出 handler")
	l.Info("local only probe", "k", "v")

	assert.Empty(t, remote.messages(), "本地形态日志器不得经远端扇出上送")
	assert.Contains(t, localProbeLine(t, dir, "local-only", "local only probe"), "local only probe")
}

// TestLocalOnlyTracksLatestNew 每次 New 都刷新本地形态日志器（热重载/测试重装配）。
func TestLocalOnlyTracksLatestNew(t *testing.T) {
	ResetLocalOnlyForTest()
	defer ResetLocalOnlyForTest()

	first := New(LogConfig{Dir: t.TempDir(), Level: "debug"}, "a")
	assert.Same(t, first, LocalOnly())
	second := New(LogConfig{Dir: t.TempDir(), Level: "debug"}, "b")
	assert.Same(t, second, LocalOnly())
}
