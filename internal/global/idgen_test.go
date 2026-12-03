package global

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestInitIDGenInvalidWorkerID 越界启动即报（fail-fast 语义：配置错误在
// bootstrap 期暴露，而非潜伏到首个生成请求）。
func TestInitIDGenInvalidWorkerID(t *testing.T) {
	assert.Error(t, InitIDGen(-1), "worker id -1 应报错")
	assert.Error(t, InitIDGen(1024), "worker id 1024 应报错")
}

// TestInitIDGenAndNext 构造后可生成（幂等重复调用覆盖实例）。
func TestInitIDGenAndNext(t *testing.T) {
	require.NoError(t, InitIDGen(1))
	t.Cleanup(func() { ResetIDGenForTest() })

	g := IDGen()
	require.NotNil(t, g)
	assert.NotZero(t, g.Next())

	// 幂等重复初始化（bootstrap 复跑形态）：实例覆盖后仍可用
	require.NoError(t, InitIDGen(2))
	assert.NotZero(t, IDGen().Next())
}
