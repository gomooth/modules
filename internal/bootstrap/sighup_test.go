package bootstrap

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// SIGHUP 处理器测试：用例给自己发信号。被测处理器停机即解除登记，同进程复跑
// 的下一轮由新实例重新登记（上一轮的处理器不得再被触发）。

// armSIGHUPSafetyNet 登记一个兜底的 SIGHUP 通道：被测处理器停机解除登记后，若
// 进程内再无其他 SIGHUP 接收者，信号回到缺省处置（终止进程）——用例收尾前再发
// 的信号由它接住；它同时证明信号确实送达。
func armSIGHUPSafetyNet(t *testing.T) <-chan os.Signal {
	t.Helper()
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGHUP)
	t.Cleanup(func() { signal.Stop(ch) })
	return ch
}

// TestSIGHUPTriggersReload 收到 SIGHUP 即触发一次重载（带超时等待：信号送达
// 异步）；停机后计数不再变化。
func TestSIGHUPTriggersReload(t *testing.T) {
	armSIGHUPSafetyNet(t)

	var calls atomic.Int32
	a := newSIGHUPApp(func() error {
		calls.Add(1)
		return nil
	}, "local")
	require.NoError(t, a.Start(context.Background()))
	t.Cleanup(func() { _ = a.Shutdown(context.Background()) })

	require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGHUP))
	require.Eventually(t, func() bool { return calls.Load() == 1 }, 2*time.Second, 10*time.Millisecond,
		"SIGHUP 应触发一次重载")

	require.NoError(t, a.Shutdown(context.Background()))
	assert.Equal(t, int32(1), calls.Load(), "停机后不得再触发")
}

// TestSIGHUPShutdownStops 停机后信号不再触发重载：信号确实送达（兜底通道收到），
// 被测处理器既不触发 reload、其信号通道也不接收（登记已解除——只退 goroutine
// 而不解除登记的话，信号会落进它的缓冲）。
func TestSIGHUPShutdownStops(t *testing.T) {
	safety := armSIGHUPSafetyNet(t)

	var calls atomic.Int32
	a := newSIGHUPApp(func() error {
		calls.Add(1)
		return nil
	}, "local")
	require.NoError(t, a.Start(context.Background()))
	require.NoError(t, a.Shutdown(context.Background()))
	h := a.(*sighupApp) // 处理 goroutine 已退出，通道可安全读

	require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGHUP))
	select {
	case <-safety:
	case <-time.After(2 * time.Second):
		t.Fatal("SIGHUP 未送达")
	}
	assert.Never(t, func() bool { return calls.Load() > 0 || len(h.ch) > 0 }, 200*time.Millisecond, 10*time.Millisecond,
		"停机后不得再触发重载，信号通道不得再接收")
}

// blockingReload 构造一个进入后阻塞、经 release 放行的 reload；entered 在每次
// 进入时发一个信号。release 经 Once 关闭，用例失败路径也能放行收尾。
type blockingReload struct {
	entered  chan struct{}
	release  chan struct{}
	once     sync.Once
	accepted atomic.Int32
}

func newBlockingReload(t *testing.T) *blockingReload {
	t.Helper()
	b := &blockingReload{entered: make(chan struct{}, 4), release: make(chan struct{})}
	t.Cleanup(b.unblock)
	return b
}

func (b *blockingReload) unblock() { b.once.Do(func() { close(b.release) }) }

func (b *blockingReload) call() error {
	b.accepted.Add(1)
	b.entered <- struct{}{}
	<-b.release
	return nil
}

// waitReloadEntered 等处理 goroutine 进入 reload（带超时）。
func waitReloadEntered(t *testing.T, b *blockingReload) {
	t.Helper()
	select {
	case <-b.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("reload 未被触发")
	}
}

// TestSIGHUPShutdownDrainsBufferedSignal 停机前排干缓冲信号：处理期间的后续信号
// 留在缓冲里，停机时若处理 goroutine 先选中它而非退出，会在停机路上多重载一次。
// 停机须解除登记、排干缓冲、再通知退出——处理中的那一次照常完成，缓冲的那个
// 不再处理。不排干时该误触发是「退出」与「缓冲信号」二选一的随机结果，故多轮
// 重复以放大检出。
func TestSIGHUPShutdownDrainsBufferedSignal(t *testing.T) {
	armSIGHUPSafetyNet(t)

	const rounds = 8
	for round := 0; round < rounds; round++ {
		b := newBlockingReload(t)
		a := newSIGHUPApp(b.call, "local")
		require.NoError(t, a.Start(context.Background()))
		h := a.(*sighupApp)

		// 信号 1：处理 goroutine 进入 reload 并阻塞
		require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGHUP))
		waitReloadEntered(t, b)
		// 信号 2：处理期间到达，留在缓冲
		require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGHUP))

		shutdownErr := make(chan error, 1)
		go func() { shutdownErr <- a.Shutdown(context.Background()) }()
		// 停机已解除登记、排干缓冲并关闭 quit（reload 仍阻塞，停机在等待）
		require.Eventually(t, func() bool {
			select {
			case <-h.quit:
				return true
			default:
				return false
			}
		}, 2*time.Second, 10*time.Millisecond, "第 %d 轮：quit 应已关闭", round)
		b.unblock()

		select {
		case err := <-shutdownErr:
			require.NoError(t, err, "第 %d 轮：处理 goroutine 放行后停机应正常完成", round)
		case <-time.After(3 * time.Second):
			t.Fatalf("第 %d 轮：停机未返回", round)
		}
		assert.Equal(t, int32(1), b.accepted.Load(), "第 %d 轮：缓冲的第二个信号不得在停机路上多重载一次", round)
	}
}

// TestSIGHUPShutdownTimeoutReturnsError 处理 goroutine 卡在 reload 时停机等待超时：
// 返回 error 让管理器记录，而非静默返回 nil（goroutine 可能仍在拉取远程配置）。
func TestSIGHUPShutdownTimeoutReturnsError(t *testing.T) {
	armSIGHUPSafetyNet(t)
	saved := sighupShutdownTimeout
	sighupShutdownTimeout = 50 * time.Millisecond
	t.Cleanup(func() { sighupShutdownTimeout = saved })

	b := newBlockingReload(t)
	a := newSIGHUPApp(b.call, "local")
	require.NoError(t, a.Start(context.Background()))
	t.Cleanup(func() { _ = a.Shutdown(context.Background()) })
	h := a.(*sighupApp)

	require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGHUP))
	waitReloadEntered(t, b)

	err := a.Shutdown(context.Background()) // reload 阻塞，等待到期
	require.Error(t, err, "停机等待超时应返回 error")
	assert.Contains(t, err.Error(), "SIGHUP handler shutdown timeout")

	// 放行后处理 goroutine 退出（不泄漏到后续用例）
	b.unblock()
	select {
	case <-h.done:
	case <-time.After(2 * time.Second):
		t.Fatal("放行后处理 goroutine 应退出")
	}
}

// TestSIGHUPReloadErrorOnlyLogged reload 返回错误只记日志、不中断：后续信号照常
// 触发（处理期间到达的信号经缓冲保留，不丢）；触发与失败日志可见。
func TestSIGHUPReloadErrorOnlyLogged(t *testing.T) {
	armSIGHUPSafetyNet(t)

	// 日志缓冲非并发安全：处理 goroutine 运行期间不读，停机后再断言
	buf := captureDefaultLog(t)
	var calls atomic.Int32
	a := newSIGHUPApp(func() error {
		calls.Add(1)
		return errors.New("boom")
	}, "remote")
	require.NoError(t, a.Start(context.Background()))
	t.Cleanup(func() { _ = a.Shutdown(context.Background()) })

	require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGHUP))
	require.Eventually(t, func() bool { return calls.Load() == 1 }, 2*time.Second, 10*time.Millisecond)

	require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGHUP))
	require.Eventually(t, func() bool { return calls.Load() == 2 }, 2*time.Second, 10*time.Millisecond,
		"reload 失败后后续信号应照常触发")

	require.NoError(t, a.Shutdown(context.Background()))
	logs := buf.String()
	assert.Contains(t, logs, "config reload triggered by SIGHUP")
	assert.Contains(t, logs, "config reload failed")
	assert.Contains(t, logs, "boom", "失败日志应带错误")
}

// TestSIGHUPLifecycle 生命周期契约：未启动即 Shutdown 为空操作；重复 Start 报错；
// 重复 Shutdown 幂等。
func TestSIGHUPLifecycle(t *testing.T) {
	armSIGHUPSafetyNet(t)

	var calls atomic.Int32
	a := newSIGHUPApp(func() error {
		calls.Add(1)
		return nil
	}, "local")

	assert.NoError(t, a.Shutdown(context.Background()), "未启动即停机应为空操作")
	require.NoError(t, a.Start(context.Background()))
	assert.Error(t, a.Start(context.Background()), "重复 Start 应报错")
	require.NoError(t, a.Shutdown(context.Background()))
	assert.NoError(t, a.Shutdown(context.Background()), "重复 Shutdown 应幂等")
	assert.Zero(t, calls.Load())
}
