package httpserver

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gomooth/framework/app"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// signalApp 启动即打信号的无操作 app：测试经它精确等待 manager 走过
// 启动段（起跑排水窗口已过），再注入运行期故障——对齐「上报方均为
// app 运行期」的通道契约。
type signalApp struct {
	started chan struct{}
}

func (a *signalApp) Start(_ context.Context) error {
	close(a.started)
	return nil
}

func (a *signalApp) Shutdown(_ context.Context) error { return nil }

// TestReportStartErrorTriggersManagerShutdown 运行期端口错误上报接线：
// 端口 Serve 错误经 ReportStartError → app.ReportFailure → manager 优雅
// 关闭、Run 返回携带端口名的错误（同步绑定后绑定失败不再走该链——
// 运行期错误链的 qst 侧接线由本用例钉住；manager 内部机制由 framework
// 仓守护）。
func TestReportStartErrorTriggersManagerShutdown(t *testing.T) {
	a := &signalApp{started: make(chan struct{})}
	mgr := app.NewManager()
	mgr.Register(a)

	errCh := make(chan error, 1)
	go func() { errCh <- mgr.Run(context.Background()) }()

	// 等 Run 走过启动段（此后上报必达：通道缓冲 1，排水已过）
	select {
	case <-a.started:
	case <-time.After(5 * time.Second):
		t.Fatal("manager 未在 5s 内启动 app")
	}

	ReportStartError("runner-test", errors.New("boom"))

	select {
	case err := <-errCh:
		require.Error(t, err, "ReportStartError 应触发优雅关闭并使 Run 返回错误")
		assert.Contains(t, err.Error(), "runner-test", "错误应携带端口名")
	case <-time.After(10 * time.Second):
		t.Fatal("ReportStartError 未触发 manager 关闭（10s 超时）")
	}
}
