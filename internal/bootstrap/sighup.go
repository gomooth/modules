package bootstrap

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/gomooth/framework/app"
	"github.com/gomooth/xerror"
)

// sighupShutdownTimeout 停机等待信号处理 goroutine 退出的上限（var：用例缩短）。
var sighupShutdownTimeout = 5 * time.Second

// sighupApp SIGHUP 手动触发一次配置重载（运维口径：kill -HUP <pid>）。reload 的
// 形态由调用方决定：远程源先拉取，Pull 成功即重载（无变化由重载链静默吸收）；
// 本地源直接重读文件。
// 实现 app.IApp，经 apps.Register 随进程生命周期启停。
type sighupApp struct {
	reload func() error
	desc   string // 重载来源描述（remote / local），进日志

	mu      sync.Mutex
	started bool
	ch      chan os.Signal
	quit    chan struct{}
	done    chan struct{} // 处理 goroutine 退出时关闭
}

var _ app.IApp = (*sighupApp)(nil)

func newSIGHUPApp(reload func() error, desc string) app.IApp {
	return &sighupApp{reload: reload, desc: desc}
}

// Start 登记 SIGHUP 并起处理 goroutine；不可重入。同步登记：Start 返回后信号
// 即被接收。通道缓冲 1：处理期间到达的信号保留到处理完成后（合并为再一次）。
func (s *sighupApp) Start(_ context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return xerror.New("SIGHUP reload handler already started")
	}
	s.ch = make(chan os.Signal, 1)
	s.quit = make(chan struct{})
	s.done = make(chan struct{})
	signal.Notify(s.ch, syscall.SIGHUP)
	s.started = true

	go s.loop()

	slog.Info("config reload on SIGHUP armed", "source", s.desc)
	return nil
}

func (s *sighupApp) loop() {
	defer close(s.done)
	for {
		// quit 优先：处理完一轮回来若已停机，直接退出，不再消费通道
		select {
		case <-s.quit:
			return
		default:
		}
		select {
		case <-s.quit:
			return
		case _, ok := <-s.ch:
			if !ok {
				return
			}
			// 信号处理属进程生命周期，无请求链路 ctx，日志走 plain 形态
			slog.Info("config reload triggered by SIGHUP")
			if err := s.reload(); err != nil {
				slog.Warn("config reload failed", "source", s.desc, "err", err)
			}
		}
	}
}

// Shutdown 解除信号登记、排干停机前缓冲的信号，再通知处理 goroutine 退出并
// 等待（调用方 ctx 或 5 秒上限）。幂等；未启动时为空操作。等待到期 goroutine
// 仍未退出（可能卡在一次拉取里）时返回 error，交管理器记录而非静默返回。
func (s *sighupApp) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	if !s.started {
		s.mu.Unlock()
		return nil
	}
	s.started = false
	ch, quit, done := s.ch, s.quit, s.done
	s.mu.Unlock()

	// 顺序不可换：Stop 返回后通道不再收到新信号，此时排干缓冲，通道保持为空
	// 再关闭 quit——处理 goroutine 只能在 quit 上醒来。若先关闭 quit 再排干，
	// goroutine 会在「退出」与「缓冲里的信号」之间随机选，停机路上多重载一次
	signal.Stop(ch)
drain:
	for {
		select {
		case <-ch:
		default:
			break drain
		}
	}
	close(quit)
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return xerror.Wrap(ctx.Err(), "SIGHUP handler shutdown cancelled")
	case <-time.After(sighupShutdownTimeout):
		return xerror.New("SIGHUP handler shutdown timeout: reload still in progress")
	}
}
