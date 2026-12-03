package lang

import (
	"context"
	"testing"

	"github.com/gomooth/locker"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/registry"
)

// cancelOnLockLocker 加锁后即取消命令 ctx，并记录解锁时收到的 ctx 错误。
type cancelOnLockLocker struct {
	cancel       context.CancelFunc
	unlocked     bool
	unlockCtxErr error
}

func (l *cancelOnLockLocker) Lock(ctx context.Context, key string) error {
	l.cancel()
	return nil
}

func (l *cancelOnLockLocker) TryLock(ctx context.Context, key string) error { return nil }

func (l *cancelOnLockLocker) UnLock(ctx context.Context, key string) error {
	l.unlocked = true
	l.unlockCtxErr = ctx.Err()
	return nil
}

func (l *cancelOnLockLocker) Close() error { return nil }
func (l *cancelOnLockLocker) Wait() error  { return nil }

var _ locker.ILocker = (*cancelOnLockLocker)(nil)

// TestReloadCommandUnlocksWithUncancelledCtx 验证命令 ctx 在执行期被取消后，
// lang:reload 的退出解锁仍使用未取消的上下文。
func TestReloadCommandUnlocksWithUncancelledCtx(t *testing.T) {
	t.Cleanup(registry.ResetForTest)

	savedCache := config.Current().Data.Cache.Enabled
	config.Current().Data.Cache.Enabled = false
	t.Cleanup(func() { config.Current().Data.Cache.Enabled = savedCache })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stub := &cancelOnLockLocker{cancel: cancel}
	savedLocker := lockerFn
	lockerFn = func() (locker.ILocker, error) { return stub, nil }
	t.Cleanup(func() { lockerFn = savedLocker })

	RegisterCommands()
	cmd, ok := registry.CommandByName("lang:reload")
	require.True(t, ok, "lang:reload 应已登记")

	require.NoError(t, cmd.Run(ctx, nil))
	require.True(t, stub.unlocked, "命令退出应调用解锁")
	assert.NoError(t, stub.unlockCtxErr, "解锁不得使用已取消的命令 ctx")
}
