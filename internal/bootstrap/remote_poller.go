package bootstrap

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gomooth/framework/app"
	"github.com/gomooth/xerror"

	"server-api/internal/config"
)

const (
	// remotePollFailureThreshold 连续失败升级 error 的阈值：每次失败 Warn（保留
	// 旧配置），连续失败达到阈值起每次追加 Error；成功一次即归零。验签失败同样计数。
	remotePollFailureThreshold = 3

	// remotePollerShutdownTimeout 停机等待拉取 goroutine 退出的上限：停机先取消
	// 拉取 ctx（在途请求立即返回），正常毫秒级退出，上限只在拉取卡死时兜底。
	remotePollerShutdownTimeout = 5 * time.Second
)

// remotePoller 远程配置轮询器：按固定间隔拉取远程配置源，拉到新内容（已验签、
// 已原子落盘）才重跑加载链；无变化不进重载链，拉取失败保留旧配置并计数。
// 实现 app.IApp，经 apps.Register 随进程生命周期启停。
type remotePoller struct {
	remote   *config.Remote
	interval time.Duration
	reload   func() error

	mu      sync.Mutex
	started bool
	ticker  *time.Ticker
	cancel  context.CancelFunc
	done    chan struct{} // 拉取 goroutine 退出时关闭

	// failures 连续失败次数（成功归零）：goroutine 写、测试读，原子访问
	failures atomic.Int32
}

var _ app.IApp = (*remotePoller)(nil)

// newRemotePoller 构造轮询器。reload 为拉到新内容后的重载回调；为 nil 时以
// mainFiles/opts 重跑加载链（与启动共用同一份入参，覆盖层档位与 .env 路径
// 前后一致）——两入参仅此时使用。须调 Start 启动。
func newRemotePoller(remote *config.Remote, mainFiles []string, opts config.LoadOptions, interval time.Duration, reload func() error) *remotePoller {
	if reload == nil {
		reload = func() error { return reloadConfig(mainFiles, opts) }
	}
	return &remotePoller{
		remote:   remote,
		interval: interval,
		reload:   reload,
	}
}

// Start 启动轮询 goroutine；不可重入，间隔须为正（ticker 要求）。入参 ctx 的
// 生命周期归调用方（管理器在 Start 返回后即取消），不作拉取 ctx。
func (p *remotePoller) Start(_ context.Context) error {
	if p.interval <= 0 {
		return xerror.Errorf("remote config poll interval must be positive, got %s", p.interval)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.started {
		return xerror.New("remote config poller already started")
	}

	// 自有可取消 ctx：停机时取消，在途拉取立即返回
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	p.done = make(chan struct{})
	p.ticker = time.NewTicker(p.interval)
	p.started = true

	go p.loop(ctx)

	slog.Info("remote config poller starting", "url", p.remote.URL(), "interval", p.interval)
	return nil
}

func (p *remotePoller) loop(ctx context.Context) {
	defer close(p.done)
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.ticker.C:
			p.poll(ctx)
		}
	}
}

// poll 单次拉取：有变更 → 重载；失败 → 计数并告警，连续达到阈值升级 error；
// 成功 → 连续失败归零。停机取消导致的失败不计。拉取 goroutine 无请求链路
// ctx，日志走 plain 形态。
func (p *remotePoller) poll(ctx context.Context) {
	changed, err := p.remote.Pull(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		n := p.failures.Add(1)
		slog.Warn("remote config poll failed", "url", p.remote.URL(), "err", err, "failures", n)
		if n >= remotePollFailureThreshold {
			slog.Error("remote config poll failed repeatedly", "url", p.remote.URL(), "failures", n)
		}
		return
	}
	p.failures.Store(0)
	if !changed {
		return
	}
	// 新内容已落盘、即将重载：这里只记拉取侧事实，重载链自身的结论（生效 /
	// 拒绝 / 静默）由重载链输出
	slog.Info("remote config changed, reloading", "url", p.remote.URL())
	if err := p.reload(); err != nil {
		slog.Error("remote config reload failed", "url", p.remote.URL(), "err", err)
	}
}

// Shutdown 停 ticker、取消在途拉取并等 goroutine 退出（调用方 ctx 或 5 秒上限），
// 最后释放远程源的空闲连接。幂等；未启动时为空操作。
func (p *remotePoller) Shutdown(ctx context.Context) error {
	p.mu.Lock()
	if !p.started {
		p.mu.Unlock()
		return nil
	}
	p.started = false
	ticker, cancel, done := p.ticker, p.cancel, p.done
	p.mu.Unlock()

	ticker.Stop()
	cancel()
	select {
	case <-done:
	case <-ctx.Done():
		slog.Warn("remote config poller stop cancelled", "url", p.remote.URL(), "err", ctx.Err())
	case <-time.After(remotePollerShutdownTimeout):
		slog.Warn("remote config poller did not stop in time", "url", p.remote.URL())
	}
	p.remote.Close()
	return nil
}
