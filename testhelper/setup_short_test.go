package testhelper

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSetupShortModeSkipsHeavyTier -short 单测档下，请求重档设施的
// setup 必须短路返回错误（走 RunMain「setup 失败 → 可见 skip」通道）。
func TestSetupShortModeSkipsHeavyTier(t *testing.T) {
	if !testing.Short() {
		t.Skip("仅 -short 单测档下验证")
	}
	opts := DefaultSetupOptions()
	opts.WithDB = true
	err := SetupTestWithOptions(opts)
	require.ErrorContains(t, err, "short mode")
}
