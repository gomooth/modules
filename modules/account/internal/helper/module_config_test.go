package helper

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"server-api/internal/config"
)

// TestOIDCEnabledReadsDeclaredConfig 读侧三态：段缺席（Modules nil）/
// enabled=false / 未登记结构体（Config nil）均为 false，仅「已登记 + 解析出
// true」为 true。直改内存态（config.Current().Modules）、进出整表还原；
// 「Register 确实登记」的接线环由 root 包 TestOIDCModuleConfigWiredViaRegister
// 经真实 config.Load 守护（helper 不能反 import root，环）。
func TestOIDCEnabledReadsDeclaredConfig(t *testing.T) {
	saved := config.Current().Modules
	t.Cleanup(func() { config.Current().Modules = saved })

	t.Run("段缺席（Modules nil）", func(t *testing.T) {
		config.Current().Modules = nil
		assert.False(t, OIDCEnabled(), "段缺席应读出缺省关")
	})

	t.Run("enabled=false", func(t *testing.T) {
		config.Current().Modules = map[string]config.ModuleConfig{
			"account": {Config: ModuleConfig{OIDC: OIDCConfig{Enabled: false}}},
		}
		assert.False(t, OIDCEnabled(), "显式 false 应读出关")
	})

	t.Run("未登记结构体（Config nil）", func(t *testing.T) {
		config.Current().Modules = map[string]config.ModuleConfig{
			"account": {Config: nil},
		}
		assert.False(t, OIDCEnabled(), "未登记结构体（类型断言失败）应读出关")
	})

	t.Run("enabled=true", func(t *testing.T) {
		config.Current().Modules = map[string]config.ModuleConfig{
			"account": {Config: ModuleConfig{OIDC: OIDCConfig{Enabled: true}}},
		}
		assert.True(t, OIDCEnabled(), "已登记且解析出 true 应读出开启")
	})
}
