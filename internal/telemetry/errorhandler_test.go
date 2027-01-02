package telemetry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"

	"server-api/internal/config"
	"server-api/internal/logger"
)

// slotRecorder 记录扇出远端槽收到哪些记录的假远端 handler。
type slotRecorder struct {
	mu     sync.Mutex
	handed []string
}

func (r *slotRecorder) Enabled(context.Context, slog.Level) bool { return true }
func (r *slotRecorder) Handle(_ context.Context, rec slog.Record) error {
	// 连属性一起记：otel 错误行的探针串在 "err" 属性里，只记 message 断言会空转
	var sb strings.Builder
	sb.WriteString(rec.Message)
	rec.Attrs(func(a slog.Attr) bool {
		a.Value = a.Value.Resolve()
		fmt.Fprintf(&sb, " %s=%v", a.Key, a.Value.Any())
		return true
	})
	r.mu.Lock()
	defer r.mu.Unlock()
	r.handed = append(r.handed, sb.String())
	return nil
}
func (r *slotRecorder) WithAttrs([]slog.Attr) slog.Handler { return r }
func (r *slotRecorder) WithGroup(string) slog.Handler      { return r }

func (r *slotRecorder) messages() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.handed...)
}

// TestOtelErrorBypassesShip 导出失败的错误行只落本地：otel 错误处理器经
// logger.LocalOnly() 输出，缺省日志器（带扇出）与远端槽都收不到——切断「错误行
// 再入同一导出管道、故障期自激挤占有界队列」的回路；对照：经缺省日志器写的普通
// 日志仍照常上送远端（旁路只针对错误处理器这一处）。
func TestOtelErrorBypassesShip(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	savedTrace, savedMetrics := config.Current().App.Trace, config.Current().App.Metrics
	config.Current().App.Trace = config.Trace{Enabled: false}
	config.Current().App.Metrics = config.Metrics{Enabled: false}
	config.Current().App.Log.Ship = logger.LogShipConfig{Enabled: true, Endpoint: "http://" + strings.TrimPrefix(srv.URL, "http://"), Level: "debug"}
	t.Cleanup(func() {
		config.Current().App.Trace, config.Current().App.Metrics = savedTrace, savedMetrics
		config.Current().App.Log.Ship = logger.LogShipConfig{}
	})
	t.Cleanup(Reset)
	t.Cleanup(logger.ResetLocalOnlyForTest)

	require.NoError(t, Init())

	// 带扇出的缺省日志器落临时目录，远端槽挂假远端：修复前 otel.Handle 的错误行会经扇出送到远端
	dir := t.TempDir()
	l := logger.New(logger.LogConfig{Dir: dir, Level: "debug", Ship: logger.LogShipConfig{Enabled: true}}, "otel-err")
	old := slog.Default()
	slog.SetDefault(l)
	t.Cleanup(func() { slog.SetDefault(old) })
	remote := &slotRecorder{}
	logger.SetShipHandler(remote)
	t.Cleanup(func() { logger.SetShipHandler(nil) })

	otel.Handle(errors.New("otel boom probe"))

	// 断言对拼接后的文本做子串判断（切片的 Contains 是整元素相等，对带属性的记录会空转）
	assert.NotContains(t, strings.Join(remote.messages(), "\n"), "otel boom probe", "导出失败的错误行不得再入上云管道")
	logFile := filepath.Join(dir, "otel-err", time.Now().Format("2006-01-02")+".log")
	data, err := os.ReadFile(logFile)
	require.NoError(t, err, "错误行应落本地文件")
	assert.Contains(t, string(data), "otel boom probe", "错误行仍应只落本地")

	slog.Info("plain probe")
	assert.Contains(t, strings.Join(remote.messages(), "\n"), "plain probe", "对照：普通日志经缺省日志器照常上送远端")
}
