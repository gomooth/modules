package bootstrap

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSIGHUPLifecycle 生命周期契约：未启动即 Shutdown 为空操作；重复 Start 报错；
// 重复 Shutdown 幂等。不依赖信号送达，全平台构建运行。
func TestSIGHUPLifecycle(t *testing.T) {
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
